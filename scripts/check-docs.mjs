#!/usr/bin/env node
// Verify structural contracts owned by:
// - agent-dev-env/rules/meta-engineering.md (rule format, SKILL.md template, model roles)
// - agent-dev-env/rules/rules.md (announcement policy, instruction-injection policy, rule index)
// - agent-dev-env/rules/agent-artifacts.md (working-document section)
// - agent-dev-env/.devcontainer/base/opencode.json (canonical instruction list)
// - parent AGENTS.md (project rule index when parent rules/ exists)
// It also validates local links in tracked web-deploy-env Markdown.
// The checker derives owner-dependent values from those files; it is not a second owner.

import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath, pathToFileURL } from 'node:url';

export const ANNOUNCEMENT_LABEL_PATTERN = /\*\*Operator announcement:\*\*/;
export const ANNOUNCEMENT_FORMAT_PATTERN =
  /Skill: <skill-id> \| Rules: <selected-rules>/;
const PROSE_EXEMPT_CHARACTERISTICS = [
  /200k/i,
  /64k/i,
  /SWE-bench/i,
  /deep reasoning/i,
  /large context/i,
  /model[- ]family/i,
];

export class FatalError extends Error {}

function toPosix(p) {
  return p.split(path.sep).join('/');
}

function isWithin(root, target) {
  const rel = path.relative(root, target);
  return rel === '' || (!rel.startsWith(`..${path.sep}`) && rel !== '..' &&
    !path.isAbsolute(rel));
}

function readText(file) {
  return fs.readFileSync(file, 'utf8');
}

function statOrNull(file) {
  try {
    return fs.statSync(file);
  } catch {
    return null;
  }
}

function lstatOrNull(file) {
  try {
    return fs.lstatSync(file);
  } catch {
    return null;
  }
}

function analyzeLines(text) {
  const lines = text.split(/\r?\n/);
  const infos = [];
  const blocks = [];
  let fence = null;
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    if (!fence) {
      const open = line.match(/^\s{0,3}(`{3,}|~{3,})(.*)$/);
      if (open) {
        fence = { char: open[1][0], len: open[1].length, start: i };
        infos.push({ inFence: true, marker: true });
      } else {
        infos.push({ inFence: false, marker: false });
      }
    } else {
      const close = line.match(/^\s{0,3}(`{3,}|~{3,})\s*$/);
      if (close && close[1][0] === fence.char && close[1].length >= fence.len) {
        infos.push({ inFence: true, marker: true });
        blocks.push({ start: fence.start, end: i });
        fence = null;
      } else {
        infos.push({ inFence: true, marker: false });
      }
    }
  }
  if (fence) {
    blocks.push({ start: fence.start, end: lines.length - 1, unclosed: true });
  }
  return { lines, infos, blocks };
}

function parseHeadings(text) {
  const { lines, infos } = analyzeLines(text);
  const headings = [];
  for (let i = 0; i < lines.length; i += 1) {
    if (infos[i].inFence) continue;
    const match = lines[i].match(/^\s{0,3}(#{1,6})[ \t]+(.+?)[ \t]*$/);
    if (!match) continue;
    let headingText = match[2];
    headingText = headingText.replace(/[ \t]+#+[ \t]*$/, '').trim();
    headings.push({ level: match[1].length, text: headingText, line: i + 1 });
  }
  return headings;
}

function slugify(text) {
  return text
    .toLowerCase()
    .trim()
    .replace(/[^\p{L}\p{N}\p{M}\p{Pc}\s-]/gu, '')
    .replace(/\s/g, '-');
}

function headingSlugMap(text) {
  const map = new Map();
  const used = new Set();
  const counts = new Map();
  for (const heading of parseHeadings(text)) {
    const base = slugify(heading.text);
    let suffix = counts.get(base) || 0;
    let slug = base;
    while (used.has(slug)) {
      suffix += 1;
      slug = `${base}-${suffix}`;
    }
    counts.set(base, suffix);
    used.add(slug);
    map.set(slug, heading);
  }
  return map;
}

function numberedHeadingIds(text) {
  const ids = new Set();
  for (const heading of parseHeadings(text)) {
    const match = heading.text.match(/^(\d+(?:\.\d+)*)\.?(?:\s|$)/);
    if (match) ids.add(match[1]);
  }
  return ids;
}

function inlineCodeRanges(line) {
  const ranges = [];
  let i = 0;
  while (i < line.length) {
    if (line[i] !== '`') {
      i += 1;
      continue;
    }
    let backslashes = 0;
    for (let j = i - 1; j >= 0 && line[j] === '\\'; j -= 1) backslashes += 1;
    if (backslashes % 2 === 1) {
      i += 1;
      continue;
    }
    let run = 1;
    while (line[i + run] === '`') run += 1;
    let k = i + run;
    let found = -1;
    while (k < line.length) {
      if (line[k] !== '`') {
        k += 1;
        continue;
      }
      let closeRun = 1;
      while (line[k + closeRun] === '`') closeRun += 1;
      if (closeRun === run) {
        found = k;
        break;
      }
      k += closeRun;
    }
    if (found === -1) {
      i += run;
    } else {
      ranges.push({ start: i, end: found + run });
      i = found + run;
    }
  }
  return ranges;
}

function posInRanges(pos, ranges) {
  for (const range of ranges) {
    if (pos >= range.start && pos < range.end) return true;
    if (pos < range.start) break;
  }
  return false;
}

function rangeEndFor(pos, ranges) {
  for (const range of ranges) {
    if (pos >= range.start && pos < range.end) return range.end;
  }
  return null;
}

function parseInlineLinks(line) {
  const codeRanges = inlineCodeRanges(line);
  const links = [];
  const unsupportedRefs = [];
  let i = 0;
  while (i < line.length) {
    if (posInRanges(i, codeRanges)) {
      i = rangeEndFor(i, codeRanges);
      continue;
    }
    if (line[i] === '\\') {
      i += 2;
      continue;
    }
    const image = line[i] === '!' && line[i + 1] === '[';
    const bracketStart = image ? i + 1 : i;
    if (line[bracketStart] !== '[') {
      i += 1;
      continue;
    }
    let depth = 1;
    let textEnd = -1;
    let j = bracketStart + 1;
    while (j < line.length) {
      if (posInRanges(j, codeRanges)) {
        j = rangeEndFor(j, codeRanges);
        continue;
      }
      if (line[j] === '\\') {
        j += 2;
        continue;
      }
      if (line[j] === '[') depth += 1;
      if (line[j] === ']') {
        depth -= 1;
        if (depth === 0) {
          textEnd = j;
          break;
        }
      }
      j += 1;
    }
    if (textEnd === -1) {
      i += 1;
      continue;
    }
    const afterText = textEnd + 1;
    if (line[afterText] === '[') {
      unsupportedRefs.push({ start: bracketStart, end: afterText + 1 });
      i = afterText + 1;
      continue;
    }
    if (line[afterText] !== '(') {
      i += 1;
      continue;
    }
    let p = afterText + 1;
    while (p < line.length && /[ \t]/.test(line[p])) p += 1;
    let dest = '';
    if (line[p] === '<') {
      const close = line.indexOf('>', p + 1);
      if (close === -1) {
        i += 1;
        continue;
      }
      dest = line.slice(p + 1, close);
      p = close + 1;
    } else {
      const start = p;
      let parenDepth = 1;
      while (p < line.length) {
        const c = line[p];
        if (c === '\\') {
          p += 2;
          continue;
        }
        if (c === '(') parenDepth += 1;
        if (c === ')') {
          parenDepth -= 1;
          if (parenDepth === 0) break;
        }
        if (/\s/.test(c) && parenDepth === 1) break;
        p += 1;
      }
      dest = line.slice(start, p);
    }
    while (p < line.length && /[ \t]/.test(line[p])) p += 1;
    if (line[p] === '"' || line[p] === "'") {
      const quote = line[p];
      p += 1;
      while (p < line.length) {
        if (line[p] === '\\') {
          p += 2;
          continue;
        }
        if (line[p] === quote) {
          p += 1;
          break;
        }
        p += 1;
      }
      while (p < line.length && /[ \t]/.test(line[p])) p += 1;
    } else if (line[p] === '(') {
      let titleDepth = 1;
      p += 1;
      while (p < line.length && titleDepth > 0) {
        if (line[p] === '(') titleDepth += 1;
        if (line[p] === ')') titleDepth -= 1;
        p += 1;
      }
      while (p < line.length && /[ \t]/.test(line[p])) p += 1;
    }
    if (line[p] !== ')') {
      i += 1;
      continue;
    }
    links.push({
      start: image ? i : bracketStart,
      end: p + 1,
      textStart: bracketStart + 1,
      textEnd: textEnd,
      text: line.slice(bracketStart + 1, textEnd),
      dest: dest.trim(),
      image,
    });
    i = p + 1;
  }
  return { links, codeRanges, unsupportedRefs };
}

function findInlineCodeSpan(text) {
  // Strip trailing fence marker lines if any; returns content between backticks.
  const lines = text.split(/\r?\n/);
  const spans = [];
  for (const line of lines) {
    for (const range of inlineCodeRanges(line)) {
      spans.push(line.slice(range.start + 1, range.end - 1));
    }
  }
  return spans;
}

function parseFrontmatter(text) {
  const lines = text.split(/\r?\n/);
  if (lines[0] !== '---') return { ok: false, reason: 'missing YAML frontmatter' };
  let close = -1;
  for (let i = 1; i < lines.length; i += 1) {
    if (lines[i] === '---') {
      close = i;
      break;
    }
  }
  if (close === -1) return { ok: false, reason: 'unterminated YAML frontmatter' };
  const fields = new Map();
  const errors = [];
  for (let i = 1; i < close; i += 1) {
    const line = lines[i];
    if (!line.trim()) continue;
    const match = line.match(/^([A-Za-z0-9_-]+):[ \t]*(.*)$/);
    if (!match) {
      errors.push(`invalid frontmatter line ${i + 1}`);
      continue;
    }
    if (fields.has(match[1])) errors.push(`duplicate frontmatter key '${match[1]}'`);
    fields.set(match[1], match[2].trim());
  }
  return { ok: true, fields, errors, close, lines };
}

function extractSection(lines, infos, headingPredicate) {
  for (let i = 0; i < lines.length; i += 1) {
    if (infos[i].inFence) continue;
    const match = lines[i].match(/^\s{0,3}(#{1,6})[ \t]+(.+?)[ \t]*$/);
    if (!match) continue;
    const level = match[1].length;
    const text = match[2];
    if (!headingPredicate(text, level)) continue;
    let end = lines.length;
    for (let j = i + 1; j < lines.length; j += 1) {
      if (infos[j].inFence) continue;
      const next = lines[j].match(/^\s{0,3}(#{1,6})[ \t]+/);
      if (next && next[1].length <= level) {
        end = j;
        break;
      }
    }
    return {
      startLine: i,
      endLine: end,
      text: lines.slice(i, end).join('\n'),
      lines: lines.slice(i, end),
      startLineNumber: i + 1,
    };
  }
  return null;
}

function extractLabeledBullets(text, label) {
  const { lines, infos } = analyzeLines(text);
  const results = [];
  const startPattern = new RegExp(`^- \\*\\*${label.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}:\\*\\*(.*)$`);
  for (let i = 0; i < lines.length; i += 1) {
    if (infos[i].inFence) continue;
    const match = lines[i].match(startPattern);
    if (!match) continue;
    const parts = [match[1].trim()];
    let j = i + 1;
    while (j < lines.length && !infos[j].inFence && /^[ \t]+\S/.test(lines[j]) && !/^\s*- /.test(lines[j])) {
      parts.push(lines[j].trim());
      j += 1;
    }
    results.push({ line: i + 1, endLine: j, text: parts.join(' ') });
  }
  return results;
}

function gitOutput(args, cwd) {
  try {
    return execFileSync('git', args, {
      cwd,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
      maxBuffer: 32 * 1024 * 1024,
    });
  } catch (error) {
    return {
      error,
      output: error && error.stdout ? String(error.stdout) : '',
    };
  }
}

function gitIsInsideWorkTree(dir) {
  const result = gitOutput(['-C', dir, 'rev-parse', '--is-inside-work-tree'], dir);
  return typeof result === 'string' && result.trim() === 'true';
}

function gitTopLevel(dir) {
  const result = gitOutput(['-C', dir, 'rev-parse', '--show-toplevel'], dir);
  if (typeof result !== 'string') return null;
  return path.resolve(result.trim());
}

function gitListMarkdown(repo, includeOthers) {
  const args = ['-C', repo, 'ls-files', '-z', '--cached'];
  if (includeOthers) args.push('--others', '--exclude-standard');
  args.push('--', '*.md');
  const result = gitOutput(args, repo);
  if (typeof result !== 'string') {
    throw new FatalError(`git discovery failed for ${repo}`);
  }
  return result.split('\0').filter(Boolean);
}

function walkMarkdown(dir) {
  const out = [];
  const stack = [dir];
  while (stack.length > 0) {
    const current = stack.pop();
    let entries;
    try {
      entries = fs.readdirSync(current, { withFileTypes: true });
    } catch {
      continue;
    }
    for (const entry of entries) {
      if (entry.name === '.git' || entry.name === 'node_modules') continue;
      const full = path.join(current, entry.name);
      const info = lstatOrNull(full);
      if (!info || info.isSymbolicLink()) continue;
      if (info.isDirectory()) stack.push(full);
      else if (info.isFile() && entry.name.toLowerCase().endsWith('.md')) out.push(full);
    }
  }
  return out;
}

export function deriveContracts(root, toolkitDir) {
  const metaPath = path.join(toolkitDir, 'rules', 'meta-engineering.md');
  const rulesPath = path.join(toolkitDir, 'rules', 'rules.md');
  const artifactsPath = path.join(toolkitDir, 'rules', 'agent-artifacts.md');
  for (const required of [metaPath, rulesPath, artifactsPath]) {
    if (!statOrNull(required)) {
      throw new FatalError(`required owner file is missing: ${toPosix(path.relative(root, required))}`);
    }
  }
  const metaText = readText(metaPath);
  const metaInfo = analyzeLines(metaText);
  const rulesText = readText(rulesPath);
  const rulesInfo = analyzeLines(rulesText);
  const artifactsText = readText(artifactsPath);
  const artifactsInfo = analyzeLines(artifactsText);

  // SKILL.md template sections from meta-engineering.md §2.3.
  const templateHeading = extractSection(
    metaInfo.lines,
    metaInfo.infos,
    (heading) => /SKILL\.md Template/i.test(heading),
  );
  if (!templateHeading) {
    throw new FatalError('meta-engineering.md is missing the SKILL.md Template section');
  }
  const templateFence = metaInfo.blocks.find(
    (block) => block.start >= templateHeading.startLine && block.end < templateHeading.endLine,
  );
  if (!templateFence) {
    throw new FatalError('meta-engineering.md SKILL.md Template section has no fenced template');
  }
  const templateLines = metaInfo.lines.slice(templateFence.start + 1, templateFence.end);
  const templateSections = [];
  for (const line of templateLines) {
    const match = line.match(/^##[ \t]+(.+?)[ \t]*$/);
    if (match) templateSections.push(match[1]);
  }
  if (templateSections.length === 0) {
    throw new FatalError('meta-engineering.md SKILL.md template has no H2 sections');
  }
  const templateText = templateLines.join('\n');
  const templateHasArtifactBullet =
    /\*\*Working artifacts:\*\*/.test(templateText) &&
    /agent-artifacts\.md/.test(templateText) &&
    /§4\b/.test(templateText) &&
    /\*\*hard constraint\*\*/i.test(templateText) &&
    /when the skill persists a working document/i.test(templateText);
  if (!templateHasArtifactBullet) {
    throw new FatalError(
      'meta-engineering.md SKILL.md template is missing the conditional Working artifacts §4 hard-constraint bullet',
    );
  }

  // Model role labels from meta-engineering.md Model Roles section.
  const rolesSection = extractSection(
    metaInfo.lines,
    metaInfo.infos,
    (heading) => /Model Roles/i.test(heading),
  );
  if (!rolesSection) {
    throw new FatalError('meta-engineering.md is missing the Model Roles section');
  }
  const roleLabels = [];
  for (let i = rolesSection.startLine; i < rolesSection.endLine; i += 1) {
    if (metaInfo.infos[i].inFence) continue;
    const match = metaInfo.lines[i].match(/^- \*\*([^*]+):\*\*/);
    if (match) roleLabels.push(match[1].trim().toLowerCase());
  }
  if (roleLabels.length === 0) {
    throw new FatalError('meta-engineering.md Model Roles section has no role labels');
  }

  // Rule prose limit and skill phase pattern from meta-engineering.md Rule File Format.
  const formatSection = extractSection(
    metaInfo.lines,
    metaInfo.infos,
    (heading) => /Rule File Format/i.test(heading),
  );
  if (!formatSection) {
    throw new FatalError('meta-engineering.md is missing the Rule File Format section');
  }
  const limitMatch = formatSection.text.match(/at most\s+(\d+)\s+Unicode code points/i);
  if (!limitMatch) {
    throw new FatalError('meta-engineering.md Rule File Format does not declare a Unicode code point limit');
  }
  const proseLimit = Number.parseInt(limitMatch[1], 10);
  const templatePhaseLiteral = metaText.match(/### Phase N: <[^>]+>/);
  if (!templatePhaseLiteral) {
    throw new FatalError('meta-engineering.md does not declare the ### Phase N: <name> pattern');
  }
  const phaseHeadingPattern = /^Phase (\d+): .+$/;

  // Announcement label/format from rules.md Operator Announcements section.
  const announcementSection = extractSection(
    rulesInfo.lines,
    rulesInfo.infos,
    (heading) => /Operator Announcements/i.test(heading),
  );
  if (!announcementSection) {
    throw new FatalError('rules.md is missing the Operator Announcements section');
  }
  const announcementSpans = findInlineCodeSpan(announcementSection.text);
  const announcementLabel = announcementSpans.find((span) => /^\*\*[^*]+:\*\*$/.test(span));
  const announcementFormat = announcementSpans.find(
    (span) => /^Skill: <[^>]+> \| Rules: <[^>]+>$/.test(span),
  );
  if (!announcementLabel || !announcementFormat) {
    throw new FatalError(
      'rules.md Operator Announcements must contain the exact label and format literals',
    );
  }
  if (!ANNOUNCEMENT_LABEL_PATTERN.test(announcementLabel) ||
      !ANNOUNCEMENT_FORMAT_PATTERN.test(announcementFormat)) {
    throw new FatalError('checker announcement marker patterns do not match the rules.md owner');
  }

  // Required config instruction paths from rules.md OpenCode Instruction Injection section.
  const injectionSection = extractSection(
    rulesInfo.lines,
    rulesInfo.infos,
    (heading) => /OpenCode Instruction Injection/i.test(heading),
  );
  if (!injectionSection) {
    throw new FatalError('rules.md is missing the OpenCode Instruction Injection section');
  }
  const requiredInstructions = findInlineCodeSpan(injectionSection.text).filter(
    (span) => /^[A-Za-z0-9._/-]+\.md$/.test(span),
  );
  if (requiredInstructions.length === 0) {
    throw new FatalError('rules.md instruction-injection policy names no instruction paths');
  }

  // Working-document contract section in agent-artifacts.md §4.
  const workingSection = extractSection(
    artifactsInfo.lines,
    artifactsInfo.infos,
    (heading) => /Working Documents/i.test(heading),
  );
  if (!workingSection) {
    throw new FatalError('agent-artifacts.md is missing the Working Documents section');
  }

  return {
    metaPath,
    rulesPath,
    artifactsPath,
    metaText,
    rulesText,
    artifactsText,
    templateSections,
    templateHasArtifactBullet,
    templateFence,
    roleLabels,
    proseLimit,
    templatePhaseLiteral: templatePhaseLiteral[0],
    phaseHeadingPattern,
    announcementLabel,
    announcementFormat,
    requiredInstructions,
  };
}

function discoverFiles(root, toolkitDir, parentDir) {
  const realSeen = new Set();
  const files = [];
  const basenameIndex = new Map();

  function addRepo(repo, kind, { includeOthers, isParent }) {
    const rels = gitListMarkdown(repo, includeOthers);
    const tracked = gitListMarkdown(repo, false);
    for (const rel of tracked) {
      if (isParent && (rel.startsWith('agent-dev-env/') || rel.startsWith('web-deploy-env/'))) {
        continue;
      }
      const full = path.resolve(repo, rel);
      const base = path.basename(rel);
      if (!basenameIndex.has(base)) basenameIndex.set(base, []);
      basenameIndex.get(base).push(full);
    }
    for (const rel of rels) {
      if (isParent && (rel.startsWith('agent-dev-env/') || rel.startsWith('web-deploy-env/'))) {
        continue;
      }
      const full = path.resolve(repo, rel);
      const lst = lstatOrNull(full);
      if (!lst || lst.isSymbolicLink() || !lst.isFile()) continue;
      let real;
      try {
        real = fs.realpathSync(full);
      } catch {
        continue;
      }
      if (realSeen.has(real)) continue;
      realSeen.add(real);
      files.push({
        kind,
        repo,
        rel,
        full,
        real,
        display: toPosix(path.relative(root, full)),
      });
    }
  }

  addRepo(toolkitDir, 'toolkit', { includeOthers: true, isParent: false });
  if (parentDir) addRepo(parentDir, 'parent', { includeOthers: true, isParent: true });

  // web-deploy-env is a link-target repository; validate its local Markdown
  // links and include it in basename resolution without applying toolkit source
  // rules or section-reference checks to its docs.
  const webDeployDir = path.join(root, 'web-deploy-env');
  const webList = gitOutput(
    ['-C', webDeployDir, 'ls-files', '-z', '--cached', '--others', '--exclude-standard', '--', '*.md'],
    webDeployDir,
  );
  const webEntries = typeof webList === 'string'
    ? webList.split('\0').filter(Boolean).map((rel) => ({
      rel,
      full: path.resolve(webDeployDir, rel),
    }))
    : walkMarkdown(webDeployDir).map((full) => ({
      rel: toPosix(path.relative(webDeployDir, full)),
      full,
    }));
  for (const entry of webEntries) {
    const lst = lstatOrNull(entry.full);
    if (!lst || lst.isSymbolicLink() || !lst.isFile()) continue;
    let real;
    try {
      real = fs.realpathSync(entry.full);
    } catch {
      continue;
    }
    const base = path.basename(entry.rel);
    if (!basenameIndex.has(base)) basenameIndex.set(base, []);
    basenameIndex.get(base).push(entry.full);
    if (realSeen.has(real)) continue;
    realSeen.add(real);
    files.push({
      kind: 'webdeploy',
      repo: webDeployDir,
      rel: entry.rel,
      full: entry.full,
      real,
      display: toPosix(path.relative(root, entry.full)),
    });
  }

  return { files, basenameIndex };
}

function createChecker(root, toolkitDir, contracts, files, basenameIndex, parentDir) {
  const diagnostics = [];
  const rootReal = fs.realpathSync(root);
  const headingCache = new Map();
  const slugCache = new Map();
  const idCache = new Map();
  const fileMap = new Map(files.map((file) => [file.full, file]));

  function addDiagnostic(file, line, message) {
    const display = typeof file === 'string' ? file : file.display;
    diagnostics.push({ file: display, line, message });
  }

  function relativeDisplay(full) {
    return toPosix(path.relative(root, full));
  }

  function anchorsFor(full) {
    if (!slugCache.has(full)) {
      let text;
      try {
        text = readText(full);
      } catch {
        text = '';
      }
      slugCache.set(full, headingSlugMap(text));
    }
    return slugCache.get(full);
  }

  function numbersFor(full) {
    if (!idCache.has(full)) {
      let text;
      try {
        text = readText(full);
      } catch {
        text = '';
      }
      idCache.set(full, numberedHeadingIds(text));
    }
    return idCache.get(full);
  }

  function resolveLinkTarget(file, rawPath) {
    let decoded;
    try {
      decoded = decodeURIComponent(rawPath);
    } catch {
      return { error: 'invalid percent-encoding in path' };
    }
    const resolved = path.resolve(path.dirname(file.full), decoded);
    if (!isWithin(root, resolved)) {
      return { error: `target escapes workspace: ${rawPath}` };
    }
    const stat = statOrNull(resolved);
    if (!stat) return { error: `missing local target: ${rawPath}`, resolved };
    let real;
    try {
      real = fs.realpathSync(resolved);
    } catch {
      real = resolved;
    }
    if (!isWithin(rootReal, real)) {
      return { error: `target escapes workspace: ${rawPath}`, resolved };
    }
    if (file.kind === 'toolkit' || file.kind === 'webdeploy') {
      const toolkitRoot = fs.realpathSync(toolkitDir);
      const webDeployRoot = fs.realpathSync(path.join(root, 'web-deploy-env'));
      if (!isWithin(toolkitRoot, real) && !isWithin(webDeployRoot, real)) {
        return {
          error: `dependency docs must not link into parent project files: ${rawPath}`,
          resolved,
        };
      }
    }
    return { resolved: real, stat };
  }

  function validateLocalLink(file, dest, line) {
    if (!dest) {
      addDiagnostic(file, line, 'empty link destination');
      return;
    }
    if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(dest) || dest.startsWith('//')) return;
    const hashIndex = dest.indexOf('#');
    let pathPart = hashIndex >= 0 ? dest.slice(0, hashIndex) : dest;
    const fragment = hashIndex >= 0 ? dest.slice(hashIndex + 1) : '';
    const queryIndex = pathPart.indexOf('?');
    if (queryIndex >= 0) pathPart = pathPart.slice(0, queryIndex);
    let targetFull;
    if (!pathPart) {
      targetFull = file.real;
    } else {
      const resolved = resolveLinkTarget(file, pathPart);
      if (resolved.error) {
        addDiagnostic(file, line, resolved.error);
        return;
      }
      targetFull = resolved.resolved;
    }
    if (!fragment) return;
    if (!/\.md$/i.test(targetFull)) return;
    const stat = statOrNull(targetFull);
    if (!stat || stat.isDirectory()) return;
    let decodedFragment;
    try {
      decodedFragment = decodeURIComponent(fragment);
    } catch {
      addDiagnostic(file, line, `invalid percent-encoding in anchor #${fragment}`);
      return;
    }
    if (!anchorsFor(targetFull).has(decodedFragment.toLowerCase())) {
      addDiagnostic(file, line, `missing anchor #${fragment} in ${relativeDisplay(targetFull)}`);
    }
  }

  function resolveSectionPath(file, rawPath, line) {
    let decoded;
    try {
      decoded = decodeURIComponent(rawPath);
    } catch {
      addDiagnostic(file, line, `invalid percent-encoding in section reference path '${rawPath}'`);
      return null;
    }
    const candidates = [];
    const isBare = !decoded.includes('/');
    if (isBare) {
      const sameDir = path.resolve(path.dirname(file.full), decoded);
      if (statOrNull(sameDir)) {
        candidates.push(sameDir);
      } else {
        const listed = [...new Set(basenameIndex.get(decoded) || [])].filter((p) => statOrNull(p));
        if (listed.length === 1) candidates.push(listed[0]);
        else if (listed.length > 1) {
          addDiagnostic(
            file,
            line,
            `ambiguous bare section-reference target '${rawPath}' (${listed.length} matches)`,
          );
          return null;
        }
      }
    } else {
      for (const base of [path.dirname(file.full), root, toolkitDir]) {
        const candidate = path.resolve(base, decoded);
        if (isWithin(root, candidate) && statOrNull(candidate)) {
          candidates.push(candidate);
          break;
        }
      }
    }
    if (candidates.length === 0) {
      addDiagnostic(file, line, `unresolved section-reference target '${rawPath}'`);
      return null;
    }
    const resolved = candidates[0];
    try {
      return fs.realpathSync(resolved);
    } catch {
      return resolved;
    }
  }

  function checkSections(file, info, linesData) {
    let blockTokens = [];
    let blockTopicPath = null;
    for (let idx = 0; idx < info.lines.length; idx += 1) {
      const templateLine = file.full === contracts.metaPath &&
        idx > contracts.templateFence.start && idx < contracts.templateFence.end;
      if (info.infos[idx].inFence && !templateLine) {
        blockTokens = [];
        blockTopicPath = null;
        continue;
      }
      const line = info.lines[idx];
      const data = linesData[idx];
      if (!line.trim() || /^\s{0,3}#{1,6}[ \t]/.test(line) ||
          /^(?:[-*+]|\d+\.)[ \t]+/.test(line) || /^\s*\|/.test(line)) {
        blockTokens = [];
        blockTopicPath = null;
      }
      const tokens = data.tokens;
      const listMatch = line.match(/^(?:[-*+]|\d+\.)[ \t]+/);
      if (listMatch) {
        const contentStart = listMatch[0].length;
        const firstToken = tokens
          .filter((token) => token.start >= contentStart)
          .sort((a, b) => a.start - b.start)[0];
        if (firstToken && firstToken.start - contentStart <= 1 && firstToken.path) {
          blockTopicPath = firstToken.path;
        }
      }
      const hasSentenceBoundary = (gap) => /[.!?](?=\s|$)/.test(gap);
      for (let pos = 0; pos < line.length; pos += 1) {
        if (line[pos] !== '§') continue;
        const rest = line.slice(pos + 1);
        const numeric = rest.match(/^\d+(?:\.\d+)*/);
        if (!numeric) {
          // Named section reference: allowed only when a Markdown link carrying
          // the reference has an anchor fragment (validated by the link pass).
          const containing = data.links.find(
            (link) => pos >= link.textStart && pos < link.textEnd,
          );
          const hasAnchor = containing && /#.+/.test(containing.dest);
          if (!hasAnchor) {
            addDiagnostic(
              file,
              idx + 1,
              'unsupported named section reference without an anchor fragment',
            );
          }
          continue;
        }
        const refNumber = numeric[0];
        let explicitPath = null;
        const containing = data.links.find(
          (link) => pos >= link.textStart && pos < link.textEnd,
        );
        if (containing) {
          const localPart = containing.dest.replace(/[#?].*$/, '');
          if (localPart && /\.md$/i.test(localPart)) explicitPath = localPart;
        }
        if (!explicitPath) {
          const candidates = [];
          for (const token of blockTokens) {
            if (token.lineIndex < idx) candidates.push(token);
          }
          for (const token of tokens) {
            if (token.end <= pos) candidates.push({ ...token, lineIndex: idx });
          }
          candidates.sort((a, b) => {
            if (a.lineIndex !== b.lineIndex) return b.lineIndex - a.lineIndex;
            return b.end - a.end;
          });
          for (const token of candidates) {
            if (!token.path) continue;
            if (token.lineIndex === idx) {
              const gap = line.slice(token.end, pos);
              if (/^[\s`)\]]*$/.test(gap) || !hasSentenceBoundary(gap)) {
                explicitPath = token.path;
                break;
              }
              continue;
            }
            if (blockTopicPath && token.path === blockTopicPath) {
              explicitPath = token.path;
              break;
            }
            const gapParts = [];
            gapParts.push(info.lines[token.lineIndex].slice(token.end));
            for (let l = token.lineIndex + 1; l < idx; l += 1) {
              gapParts.push(info.lines[l]);
            }
            gapParts.push(line.slice(0, pos));
            if (!hasSentenceBoundary(gapParts.join('\n'))) {
              explicitPath = token.path;
              break;
            }
          }
        }
        let targetFull;
        if (explicitPath) {
          targetFull = resolveSectionPath(file, explicitPath, idx + 1);
          if (!targetFull) continue;
        } else {
          targetFull = file.real;
        }
        if (!/\.md$/i.test(targetFull)) {
          addDiagnostic(
            file,
            idx + 1,
            `section reference §${refNumber} targets a non-Markdown file ${relativeDisplay(targetFull)}`,
          );
        } else if (!numbersFor(targetFull).has(refNumber)) {
          addDiagnostic(
            file,
            idx + 1,
            `unresolved section reference §${refNumber} in ${relativeDisplay(targetFull)}`,
          );
        }
      }
      for (const token of tokens) {
        blockTokens.push({ ...token, lineIndex: idx });
      }
    }
  }

  function checkRuleFile(file, text) {
    const info = analyzeLines(text);
    if (info.lines[0] && info.lines[0].replace(/^\uFEFF/, '').trim() === '---') {
      addDiagnostic(file, 1, 'shared rules must not have YAML frontmatter');
    }
    const headings = [];
    for (let i = 0; i < info.lines.length; i += 1) {
      if (info.infos[i].inFence) continue;
      const match = info.lines[i].match(/^\s{0,3}(#{1,6})[ \t]+(.+?)[ \t]*$/);
      if (!match) continue;
      let headingText = match[2].replace(/[ \t]+#+[ \t]*$/, '').trim();
      headings.push({ level: match[1].length, text: headingText, line: i + 1 });
    }
    let titleCount = 0;
    let expectedH1 = 1;
    let currentH1 = null;
    let expectedH2 = 1;
    let currentH2 = null;
    let expectedH3 = 1;
    for (const heading of headings) {
      if (heading.level === 1) {
        const numbered = heading.text.match(/^(\d+)\.\s+(.+)$/);
        if (!numbered) {
          titleCount += 1;
          if (titleCount > 1) {
            addDiagnostic(file, heading.line, 'shared rules may have only one unnumbered H1 title');
          } else if (heading.line !== headings[0]?.line) {
            addDiagnostic(file, heading.line, 'unnumbered H1 title must be the first heading');
          }
          currentH1 = null;
          currentH2 = null;
          continue;
        }
        if (titleCount === 0) {
          addDiagnostic(file, heading.line, 'shared rules must start with an unnumbered H1 title');
        }
        const n = Number.parseInt(numbered[1], 10);
        if (n !== expectedH1) {
          addDiagnostic(file, heading.line, `H1 section ${n} should be ${expectedH1}`);
        }
        expectedH1 = Math.max(expectedH1, n + 1);
        currentH1 = n;
        expectedH2 = 1;
        currentH2 = null;
      } else if (heading.level === 2) {
        const match = heading.text.match(/^(\d+)\.(\d+)[ \t]+(.+)$/);
        if (!match) {
          addDiagnostic(file, heading.line, "H2 heading must use 'N.M Title'");
          continue;
        }
        const n = Number.parseInt(match[1], 10);
        const m = Number.parseInt(match[2], 10);
        if (currentH1 === null || n !== currentH1) {
          addDiagnostic(file, heading.line, `H2 ${n}.${m} must be under H1 section ${currentH1 ?? '?'}`);
        }
        if (m !== expectedH2) {
          addDiagnostic(file, heading.line, `H2 subsection ${n}.${m} should be ${n}.${expectedH2}`);
        }
        expectedH2 = Math.max(expectedH2, m + 1);
        currentH2 = { n, m };
        expectedH3 = 1;
      } else if (heading.level === 3) {
        const match = heading.text.match(/^(\d+)\.(\d+)\.(\d+)[ \t]+(.+)$/);
        if (!match) {
          addDiagnostic(file, heading.line, "H3 heading must use 'N.M.K Title'");
          continue;
        }
        const n = Number.parseInt(match[1], 10);
        const m = Number.parseInt(match[2], 10);
        const k = Number.parseInt(match[3], 10);
        if (!currentH2 || currentH2.n !== n || currentH2.m !== m) {
          addDiagnostic(
            file,
            heading.line,
            `H3 ${n}.${m}.${k} must be under H2 subsection ${currentH2 ? `${currentH2.n}.${currentH2.m}` : '?'}`,
          );
        }
        if (k !== expectedH3) {
          addDiagnostic(file, heading.line, `H3 subsection ${n}.${m}.${k} should be ${n}.${m}.${expectedH3}`);
        }
        expectedH3 = Math.max(expectedH3, k + 1);
      } else {
        addDiagnostic(file, heading.line, 'shared rules allow only H1, H2, and H3 headings');
      }
    }
    if (titleCount === 0) {
      addDiagnostic(file, 1, 'shared rules must have one unnumbered H1 title');
    }
    // Prose line length.
    for (let i = 0; i < info.lines.length; i += 1) {
      if (info.infos[i].inFence) continue;
      const line = info.lines[i];
      if (!line.trim()) continue;
      if (/^\s{0,3}#{1,6}[ \t]/.test(line)) continue;
      if (/^\s*\|/.test(line)) continue;
      const length = Array.from(line).length;
      if (length <= contracts.proseLimit) continue;
      const parsed = parseInlineLinks(line);
      const hasLongCode = parsed.codeRanges.some(
        (range) => Array.from(line.slice(range.start, range.end)).length > contracts.proseLimit,
      );
      const hasLongDest = parsed.links.some(
        (link) => Array.from(link.dest).length > contracts.proseLimit,
      );
      const urlMatch = line.match(/(?:https?:\/\/|www\.)[^\s<>()]+/g) || [];
      const hasLongUrl = urlMatch.some(
        (url) => Array.from(url).length > contracts.proseLimit,
      );
      if (hasLongCode || hasLongDest || hasLongUrl) continue;
      addDiagnostic(
        file,
        i + 1,
        `prose line exceeds ${contracts.proseLimit} Unicode code points (${length})`,
      );
    }
    return info;
  }

  function checkRuleIndex(toolkitDir, file) {
    const rulesDir = path.join(toolkitDir, 'rules');
    let actual = [];
    try {
      actual = fs.readdirSync(rulesDir)
        .filter((name) => name.endsWith('.md') && name !== 'rules.md')
        .sort();
    } catch {
      addDiagnostic(file, 1, 'cannot read shared rules directory');
      return;
    }
    const info = analyzeLines(contracts.rulesText);
    const section = extractSection(
      info.lines,
      info.infos,
      (heading) => /Rule Index/i.test(heading),
    );
    if (!section) {
      addDiagnostic(file, 1, 'rules.md is missing the Rule Index section');
      return;
    }
    const entries = [];
    for (let i = section.startLine; i < section.endLine; i += 1) {
      if (info.infos[i].inFence) continue;
      const line = info.lines[i];
      if (!/^\s*\|/.test(line)) continue;
      const cells = line.split('|').map((cell) => cell.trim());
      if (cells.length < 3) continue;
      const first = cells[1].replace(/^`|`$/g, '').trim();
      if (/^[A-Za-z0-9._-]+\.md$/.test(first)) {
        entries.push({ name: first, line: i + 1 });
      }
    }
    const counts = new Map();
    for (const entry of entries) {
      counts.set(entry.name, (counts.get(entry.name) || 0) + 1);
      if (!actual.includes(entry.name)) {
        addDiagnostic(file, entry.line, `rules index lists unknown rule '${entry.name}'`);
      }
    }
    for (const name of actual) {
      const count = counts.get(name) || 0;
      if (count === 0) {
        addDiagnostic(file, section.startLineNumber, `rules index is missing '${name}'`);
      } else if (count > 1) {
        addDiagnostic(file, section.startLineNumber, `rules index lists '${name}' more than once`);
      }
    }
  }

  function checkParentRuleIndex() {
    if (!parentDir) return;
    const rulesDir = path.join(parentDir, 'rules');
    if (!statOrNull(rulesDir) || !statOrNull(rulesDir).isDirectory()) return;
    const agentsPath = path.join(parentDir, 'AGENTS.md');
    const display = relativeDisplay(agentsPath);
    if (!statOrNull(agentsPath) || !statOrNull(agentsPath).isFile()) {
      addDiagnostic({ display }, 1, 'parent AGENTS.md is required to index project rules');
      return;
    }
    let actual = [];
    try {
      actual = fs.readdirSync(rulesDir)
        .filter((name) => name.endsWith('.md'))
        .sort();
    } catch {
      addDiagnostic({ display }, 1, 'cannot read parent rules directory');
      return;
    }
    const info = analyzeLines(readText(agentsPath));
    const section = extractSection(
      info.lines,
      info.infos,
      (heading, level) => level === 2 && /^Project Rules$/i.test(heading.trim()),
    );
    if (!section) {
      addDiagnostic(
        { display },
        1,
        "AGENTS.md is missing the '## Project Rules' rule index section",
      );
      return;
    }
    const entries = [];
    for (let i = section.startLine; i < section.endLine; i += 1) {
      if (info.infos[i].inFence) continue;
      const parsed = parseInlineLinks(info.lines[i]);
      for (const link of parsed.links) {
        const target = link.dest.replace(/[#?].*$/, '').replace(/^\.\//, '');
        const match = target.match(/^rules\/([A-Za-z0-9._-]+\.md)$/);
        if (match) entries.push({ name: match[1], line: i + 1 });
      }
    }
    const counts = new Map();
    for (const entry of entries) {
      counts.set(entry.name, (counts.get(entry.name) || 0) + 1);
      if (!actual.includes(entry.name)) {
        addDiagnostic(
          { display },
          entry.line,
          `project rules index lists unknown rule 'rules/${entry.name}'`,
        );
      }
    }
    for (const name of actual) {
      const count = counts.get(name) || 0;
      if (count === 0) {
        addDiagnostic(
          { display },
          section.startLineNumber,
          `project rules index is missing 'rules/${name}'`,
        );
      } else if (count > 1) {
        addDiagnostic(
          { display },
          section.startLineNumber,
          `project rules index lists 'rules/${name}' more than once`,
        );
      }
    }
  }

  function checkSkill(file, dirName, text) {
    const fm = parseFrontmatter(text);
    if (!fm.ok) {
      addDiagnostic(file, 1, fm.reason);
      return;
    }
    for (const error of fm.errors) addDiagnostic(file, 1, error);
    const keys = [...fm.fields.keys()];
    const allowedKeys = ['name', 'description'];
    for (const key of keys) {
      if (!allowedKeys.includes(key)) addDiagnostic(file, 1, `unexpected frontmatter key '${key}'`);
    }
    for (const key of allowedKeys) {
      if (!fm.fields.has(key) || !fm.fields.get(key)) {
        addDiagnostic(file, 1, `frontmatter is missing '${key}'`);
      }
    }
    const name = fm.fields.get('name') || '';
    if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name)) {
      addDiagnostic(file, 1, `invalid kebab-case skill name '${name}'`);
    }
    if (name !== dirName) {
      addDiagnostic(file, 1, `skill name '${name}' does not match directory '${dirName}'`);
    }
    const body = fm.lines.slice(fm.close + 1).join('\n');
    const info = analyzeLines(body);
    const bodyLineOffset = fm.close + 1;
    const headings = [];
    for (let i = 0; i < info.lines.length; i += 1) {
      if (info.infos[i].inFence) continue;
      const match = info.lines[i].match(/^\s{0,3}(#{1,6})[ \t]+(.+?)[ \t]*$/);
      if (!match) continue;
      headings.push({
        level: match[1].length,
        text: match[2].replace(/[ \t]+#+[ \t]*$/, '').trim(),
        line: i + 1 + bodyLineOffset,
      });
    }
    const h2 = headings.filter((h) => h.level === 2).map((h) => h.text);
    if (h2.length !== contracts.templateSections.length ||
        h2.some((text, index) => text !== contracts.templateSections[index])) {
      addDiagnostic(
        file,
        1,
        `skill H2 sections must be exactly: ${contracts.templateSections.join(', ')}`,
      );
    }
    for (const heading of headings) {
      if (heading.level === 1 || heading.level > 3) {
        addDiagnostic(file, heading.line, 'skill allows only H2 sections and Phase H3 subsections');
      } else if (heading.level === 3) {
        if (heading.text.startsWith('Phase ')) {
          // Placement and sequence are checked below using the H2 context.
        } else {
          addDiagnostic(file, heading.line, 'skill H3 subsections must match ### Phase N: <name>');
        }
      }
    }
    // H3 placement and sequence.
    let currentH2 = null;
    let expectedPhase = 1;
    for (const heading of headings) {
      if (heading.level === 2) {
        currentH2 = heading.text;
        if (currentH2 === 'Execution Rules') expectedPhase = 1;
        continue;
      }
      if (heading.level !== 3) continue;
      if (currentH2 !== 'Execution Rules') {
        addDiagnostic(file, heading.line, 'skill H3 subsections are allowed only inside Execution Rules');
      }
      const match = heading.text.match(contracts.phaseHeadingPattern);
      if (!match) {
        addDiagnostic(file, heading.line, 'skill H3 subsection must match ### Phase N: <name>');
      } else {
        const n = Number.parseInt(match[1], 10);
        if (n !== expectedPhase) {
          addDiagnostic(file, heading.line, `phase ${n} should be phase ${expectedPhase}`);
        }
        expectedPhase = Math.max(expectedPhase, n + 1);
      }
    }
    const script = fm.lines.slice(fm.close + 1).join('\n');
    const executionPreamble = (() => {
      let start = -1;
      let end = info.lines.length;
      for (let i = 0; i < info.lines.length; i += 1) {
        if (info.infos[i].inFence) continue;
        if (start === -1) {
          const match = info.lines[i].match(/^\s{0,3}##[ \t]+(.+?)[ \t]*$/);
          if (match && match[1].trim() === 'Execution Rules') start = i + 1;
        } else if (/^\s{0,3}#{1,3}[ \t]+/.test(info.lines[i])) {
          end = i;
          break;
        }
      }
      return { start, end };
    })();
    const executionSection = (() => {
      let start = -1;
      let end = info.lines.length;
      for (let i = 0; i < info.lines.length; i += 1) {
        if (info.infos[i].inFence) continue;
        const match = info.lines[i].match(/^\s{0,3}(#{1,2})[ \t]+(.+?)[ \t]*$/);
        if (!match) continue;
        if (start === -1 && match[1].length === 2 && match[2].trim() === 'Execution Rules') {
          start = i;
        } else if (start !== -1 && match[1].length <= 2) {
          end = i;
          break;
        }
      }
      return start === -1 ? '' : info.lines.slice(start, end).join('\n');
    })();
    const modelRoles = extractLabeledBullets(script, 'Model role');
    if (modelRoles.length !== 1) {
      addDiagnostic(file, 1, `skill must have exactly one **Model role:** bullet (found ${modelRoles.length})`);
    } else {
      const roleText = modelRoles[0].text.toLowerCase();
      if (!contracts.roleLabels.some((label) => roleText.includes(label))) {
        addDiagnostic(
          file,
          modelRoles[0].line + bodyLineOffset,
          `model role must name one of: ${contracts.roleLabels.join(', ')}`,
        );
      }
    }
    for (const pattern of PROSE_EXEMPT_CHARACTERISTICS) {
      if (pattern.test(script)) {
        addDiagnostic(file, 1, `skill restates model-role characteristic matching ${pattern}`);
      }
    }
    const artifactBullets = extractLabeledBullets(script, 'Working artifacts');
    if (artifactBullets.length > 1) {
      addDiagnostic(
        file,
        1,
        `skill must have at most one **Working artifacts:** bullet (found ${artifactBullets.length})`,
      );
    } else if (artifactBullets.length === 1) {
      const bullet = artifactBullets[0];
      const lineIndex = bullet.line - 1;
      if (executionPreamble.start === -1 ||
          lineIndex < executionPreamble.start || lineIndex >= executionPreamble.end) {
        addDiagnostic(
          file,
          1,
          '**Working artifacts:** bullet must be in the Execution Rules preamble before the first phase',
        );
      }
      if (!/agent-artifacts\.md/.test(bullet.text) || !/§4\b/.test(bullet.text)) {
        addDiagnostic(
          file,
          1,
          '**Working artifacts:** bullet must reference agent-artifacts.md §4',
        );
      }
      if (!/\*\*hard constraint\*\*/i.test(bullet.text)) {
        addDiagnostic(
          file,
          1,
          '**Working artifacts:** bullet must mark the requirement as a hard constraint',
        );
      }
      const scriptLines = script.split(/\r?\n/);
      for (let i = 0; i < scriptLines.length; i += 1) {
        const lineNumber = i + 1;
        if (info.infos[i] && info.infos[i].inFence) continue;
        if (lineNumber >= bullet.line && lineNumber < bullet.endLine) continue;
        if (/docs\/tmp\/[A-Za-z0-9_.<-]/.test(scriptLines[i])) {
          addDiagnostic(
            file,
            lineNumber + bodyLineOffset,
            'artifact path may appear only in the **Working artifacts:** bullet',
          );
        }
      }
    }
    // Silence unused variable warning for executionSection only if needed; keep
    // a check that Execution Rules exists.
    if (executionSection === '' && !h2.includes('Execution Rules')) {
      addDiagnostic(file, 1, 'skill is missing Execution Rules');
    }
  }

  function checkConfig(root, toolkitDir) {
    const configPath = path.join(toolkitDir, '.devcontainer', 'base', 'opencode.json');
    const display = relativeDisplay(configPath);
    if (!statOrNull(configPath)) {
      addDiagnostic(display, 1, 'canonical opencode.json is missing');
      return;
    }
    let config;
    try {
      config = JSON.parse(readText(configPath));
    } catch (error) {
      addDiagnostic(display, 1, `canonical opencode.json is invalid JSON: ${error.message}`);
      return;
    }
    if (!Array.isArray(config.instructions) || config.instructions.length === 0) {
      addDiagnostic(display, 1, 'instructions must be a non-empty array');
      return;
    }
    for (const instruction of config.instructions) {
      if (typeof instruction !== 'string' || instruction.length === 0) {
        addDiagnostic(display, 1, 'instructions entries must be non-empty strings');
        continue;
      }
      if (/[*?[\]{}]/.test(instruction)) {
        addDiagnostic(display, 1, `instructions entry '${instruction}' must not be a glob`);
      }
      if (path.isAbsolute(instruction)) {
        addDiagnostic(display, 1, `instructions entry '${instruction}' must be relative`);
      }
    }
    for (const required of contracts.requiredInstructions) {
      if (!config.instructions.includes(required)) {
        addDiagnostic(display, 1, `instructions must include '${required}'`);
      }
    }
    const routerPath = path.join(toolkitDir, 'rules', 'rules.md');
    if (!statOrNull(routerPath)) {
      addDiagnostic(display, 1, 'toolkit router path agent-dev-env/rules/rules.md does not exist');
    }
  }

  function run() {
    let checked = 0;
    for (const file of files) {
      const text = readText(file.full);
      const info = analyzeLines(text);
      const linesData = new Array(info.lines.length);
      for (let i = 0; i < info.lines.length; i += 1) {
        const templateLine = file.full === contracts.metaPath &&
          i > contracts.templateFence.start && i < contracts.templateFence.end;
        if (info.infos[i].inFence && !templateLine) {
          linesData[i] = { tokens: [], links: [], codeRanges: [] };
          continue;
        }
        const line = info.lines[i];
        const parsed = parseInlineLinks(line);
        const codeRanges = parsed.codeRanges;
        for (const unsupported of parsed.unsupportedRefs) {
          addDiagnostic(file, i + 1, 'unsupported reference-style link syntax');
        }
        if (/^\s{0,3}\[[^\]]+\]:\s*\S+/.test(line)) {
          addDiagnostic(file, i + 1, 'unsupported reference-style link definition');
        }
        for (const link of parsed.links) {
          validateLocalLink(file, link.dest, i + 1);
        }
        const tokens = [];
        for (const link of parsed.links) {
          const pathPart = link.dest.replace(/[#?].*$/, '');
          if (pathPart && /\.md$/i.test(pathPart)) {
            tokens.push({ start: link.start, end: link.end, path: pathPart });
          }
        }
        const pathPattern = /(?:[A-Za-z0-9_.-]+\/)*[A-Za-z0-9_.-]+\.md\b/g;
        let match;
        while ((match = pathPattern.exec(line)) !== null) {
          const start = match.index;
          const end = start + match[0].length;
          const before = line.slice(0, start);
          const tokenStart = before.lastIndexOf(' ') + 1;
          const containingToken = line.slice(tokenStart, end);
          if (/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(containingToken) ||
              containingToken.startsWith('//')) {
            continue;
          }
          tokens.push({ start, end, path: match[0] });
        }
        linesData[i] = { tokens, links: parsed.links, codeRanges };
      }
      if (file.kind !== 'webdeploy') checkSections(file, info, linesData);
      checked += 1;
    }

    // Shared-rule format and index.
    const rulesDir = path.join(toolkitDir, 'rules');
    let ruleFiles = [];
    try {
      ruleFiles = fs.readdirSync(rulesDir).filter((name) => name.endsWith('.md')).sort();
    } catch {
      throw new FatalError('cannot read agent-dev-env/rules');
    }
    const rulesTextFile = files.find(
      (file) => file.full === path.join(toolkitDir, 'rules', 'rules.md') ||
        file.real === fs.realpathSync(contracts.rulesPath),
    );
    for (const name of ruleFiles) {
      const full = path.join(rulesDir, name);
      const entry = files.find((file) => file.full === full || file.real === (statOrNull(full) ? fs.realpathSync(full) : full));
      const fileObj = entry || {
        kind: 'toolkit',
        repo: toolkitDir,
        rel: `rules/${name}`,
        full,
        real: full,
        display: relativeDisplay(full),
      };
      if (name.endsWith('-standards.md')) {
        addDiagnostic(
          fileObj,
          1,
          "shared rule filename must not use the '-standards.md' suffix",
        );
      }
      checkRuleFile(fileObj, readText(full));
    }
    const rulesOwnerDisplay = relativeDisplay(contracts.rulesPath);
    checkRuleIndex(toolkitDir, {
      full: contracts.rulesPath,
      display: rulesOwnerDisplay,
    });
    checkParentRuleIndex();

    // Skills.
    const skillsDir = path.join(toolkitDir, 'skills');
    let skillDirs = [];
    try {
      skillDirs = fs.readdirSync(skillsDir, { withFileTypes: true })
        .filter((entry) => entry.isDirectory())
        .map((entry) => entry.name)
        .sort();
    } catch {
      throw new FatalError('cannot read agent-dev-env/skills');
    }
    for (const dirName of skillDirs) {
      const full = path.join(skillsDir, dirName, 'SKILL.md');
      const entry = files.find((file) => file.full === full);
      const fileObj = entry || {
        kind: 'toolkit',
        repo: toolkitDir,
        rel: `skills/${dirName}/SKILL.md`,
        full,
        real: full,
        display: relativeDisplay(full),
      };
      if (!statOrNull(full)) {
        addDiagnostic(fileObj, 1, 'skill directory is missing SKILL.md');
        continue;
      }
      checkSkill(fileObj, dirName, readText(full));
    }

    // Announcement marker single owner across source repositories.
    for (const file of files) {
      if (file.full === contracts.rulesPath) continue;
      const text = readText(file.full);
      for (const [marker, name] of [
        [contracts.announcementLabel, 'announcement label'],
        [contracts.announcementFormat, 'announcement format literal'],
      ]) {
        let index = text.indexOf(marker);
        while (index !== -1) {
          const line = text.slice(0, index).split(/\r?\n/).length;
          addDiagnostic(file, line, `${name} may appear only in rules.md owner`);
          index = text.indexOf(marker, index + marker.length);
        }
      }
    }

    checkConfig(root, toolkitDir);

    // Deduplicate diagnostics preserving deterministic order.
    const seen = new Set();
    const unique = [];
    for (const diag of diagnostics) {
      const key = `${diag.file}:${diag.line}:${diag.message}`;
      if (seen.has(key)) continue;
      seen.add(key);
      unique.push(diag);
    }
    unique.sort((a, b) => {
      if (a.file !== b.file) return a.file < b.file ? -1 : 1;
      if (a.line !== b.line) return a.line - b.line;
      return a.message < b.message ? -1 : a.message > b.message ? 1 : 0;
    });
    return { checked, diagnostics: unique };
  }

  return run();
}

export function checkWorkspace(rootArg = '.') {
  const root = path.resolve(rootArg);
  if (!statOrNull(root) || !statOrNull(root).isDirectory()) {
    throw new FatalError(`workspace root is not a directory: ${rootArg}`);
  }
  const toolkitDir = path.join(root, 'agent-dev-env');
  if (!statOrNull(toolkitDir) || !statOrNull(toolkitDir).isDirectory()) {
    throw new FatalError('missing agent-dev-env workspace layout directory');
  }
  const toolkitTop = gitTopLevel(toolkitDir);
  if (!toolkitTop || fs.realpathSync(toolkitTop) !== fs.realpathSync(toolkitDir) ||
      !gitIsInsideWorkTree(toolkitDir)) {
    throw new FatalError('agent-dev-env is not a Git repository root');
  }
  const webDeployDir = path.join(root, 'web-deploy-env');
  if (!statOrNull(webDeployDir) || !statOrNull(webDeployDir).isDirectory()) {
    throw new FatalError('missing sibling web-deploy-env link-target repository');
  }
  let parentDir = null;
  const rootTop = gitTopLevel(root);
  if (rootTop && fs.realpathSync(rootTop) === fs.realpathSync(root) &&
      gitIsInsideWorkTree(root)) {
    parentDir = root;
  }
  const contracts = deriveContracts(root, toolkitDir);
  const { files, basenameIndex } = discoverFiles(root, toolkitDir, parentDir);
  const result = createChecker(root, toolkitDir, contracts, files, basenameIndex, parentDir);
  return { ...result, contracts, files };
}

export function parseArgs(argv) {
  let root = '.';
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--root') {
      if (i + 1 >= argv.length) throw new FatalError('--root requires a value');
      root = argv[i + 1];
      i += 1;
    } else if (arg.startsWith('--root=')) {
      root = arg.slice('--root='.length);
      if (!root) throw new FatalError('--root requires a value');
    } else {
      throw new FatalError(`unknown argument: ${arg}`);
    }
  }
  return { root };
}

export function main(argv = process.argv.slice(2)) {
  try {
    const { root } = parseArgs(argv);
    const result = checkWorkspace(root);
    if (result.diagnostics.length > 0) {
      for (const diag of result.diagnostics) {
        process.stderr.write(`${diag.file}:${diag.line}: ${diag.message}\n`);
      }
      process.stderr.write(`check-docs: ${result.diagnostics.length} failure(s)\n`);
      return 1;
    }
    process.stdout.write(`check-docs: OK (${result.checked} files checked)\n`);
    return 0;
  } catch (error) {
    if (error instanceof FatalError) {
      process.stderr.write(`check-docs: ${error.message}\n`);
      return 1;
    }
    throw error;
  }
}

const isMain = process.argv[1] &&
  import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href;
if (isMain) {
  process.exitCode = main();
}
