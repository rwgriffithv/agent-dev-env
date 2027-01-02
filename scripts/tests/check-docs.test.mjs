import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import {
  ANNOUNCEMENT_FORMAT_PATTERN,
  ANNOUNCEMENT_LABEL_PATTERN,
  deriveContracts,
} from '../check-docs.mjs';

const TEST_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(TEST_DIR, '..', '..');
const CHECKER = path.join(REPO_ROOT, 'scripts', 'check-docs.mjs');
const TRACKED = execFileSync('git', ['-C', REPO_ROOT, 'ls-files', '-z'], {
  encoding: 'utf8',
}).split('\0').filter(Boolean);
const WEB_DEPLOY_ROOT = path.resolve(REPO_ROOT, '..', 'web-deploy-env');
const WEB_TRACKED = execFileSync('git', ['-C', WEB_DEPLOY_ROOT, 'ls-files', '-z'], {
  encoding: 'utf8',
}).split('\0').filter(Boolean);

function git(repo, args) {
  return execFileSync('git', ['-C', repo, ...args], {
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  });
}

function initGit(repo) {
  git(repo, ['init', '-q']);
  git(repo, ['add', '-A']);
  git(repo, ['-c', 'user.name=Test', '-c', 'user.email=test@example.com', 'commit', '-q', '-m', 'init', '--allow-empty']);
}

function writeFile(root, rel, content) {
  const full = path.join(root, rel);
  fs.mkdirSync(path.dirname(full), { recursive: true });
  fs.writeFileSync(full, content);
  return full;
}

function addTracked(repo, rel, content) {
  const full = writeFile(repo, rel, content);
  git(repo, ['add', rel]);
  return full;
}

function addIndexedRule(ws, name, content) {
  const file = writeFile(ws.toolkit, `rules/${name}`, content);
  const rulesPath = path.join(ws.toolkit, 'rules', 'rules.md');
  const original = fs.readFileSync(rulesPath, 'utf8');
  const row = `| \`${name}\` | test rule |\n`;
  const marker = '\n\nProject rules live in the project';
  assert.ok(original.includes(marker), 'rules index marker not found');
  fs.writeFileSync(rulesPath, original.replace(marker, `\n${row}${marker}`));
  return file;
}

function createWorkspace(t, { parentGit = true } = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'check-docs-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const toolkit = path.join(root, 'agent-dev-env');
  const webdeploy = path.join(root, 'web-deploy-env');
  fs.mkdirSync(toolkit, { recursive: true });
  fs.mkdirSync(webdeploy, { recursive: true });
  for (const rel of TRACKED) {
    if (rel === '.git' || rel.startsWith('.git/')) continue;
    const src = path.join(REPO_ROOT, rel);
    if (!fs.existsSync(src)) continue;
    const dst = path.join(toolkit, rel);
    fs.mkdirSync(path.dirname(dst), { recursive: true });
    fs.copyFileSync(src, dst);
  }
  for (const rel of WEB_TRACKED) {
    const src = path.join(WEB_DEPLOY_ROOT, rel);
    if (!fs.existsSync(src)) continue;
    const dst = path.join(webdeploy, rel);
    fs.mkdirSync(path.dirname(dst), { recursive: true });
    fs.copyFileSync(src, dst);
  }
  initGit(toolkit);
  if (parentGit) {
    fs.writeFileSync(path.join(root, '.gitignore'), 'docs/tmp/\n.opencode-state\n');
    git(root, ['init', '-q']);
    git(root, ['add', '.gitignore']);
    git(root, ['-c', 'user.name=Test', '-c', 'user.email=test@example.com', 'commit', '-q', '-m', 'init']);
  }
  return { root, toolkit, webdeploy };
}

function runChecker(root) {
  return spawnSync(process.execPath, [CHECKER, '--root', root], {
    encoding: 'utf8',
  });
}

function expectPass(ws) {
  const result = runChecker(ws.root);
  assert.equal(result.status, 0, `expected pass:\n${result.stderr}${result.stdout}`);
}

function expectFail(ws, pattern) {
  const result = runChecker(ws.root);
  assert.notEqual(result.status, 0, `expected failure, got success:\n${result.stdout}`);
  if (pattern) {
    assert.match(result.stderr, pattern, result.stderr);
  }
  return result;
}

function mutateFile(file, transform) {
  const original = fs.readFileSync(file, 'utf8');
  const next = typeof transform === 'function' ? transform(original) : transform;
  fs.writeFileSync(file, next);
  return () => fs.writeFileSync(file, original);
}

function removeLabeledBullet(text, label) {
  const lines = text.split('\n');
  const out = [];
  for (let i = 0; i < lines.length; i += 1) {
    if (lines[i].startsWith(`- **${label}:**`)) {
      i += 1;
      while (i < lines.length && /^\s{2,}\S/.test(lines[i])) i += 1;
      i -= 1;
      continue;
    }
    out.push(lines[i]);
  }
  return out.join('\n');
}

function replaceLabeledBullet(text, label, replacement) {
  const lines = text.split('\n');
  const out = [];
  let inserted = false;
  for (let i = 0; i < lines.length; i += 1) {
    if (lines[i].startsWith(`- **${label}:**`)) {
      i += 1;
      while (i < lines.length && /^\s{2,}\S/.test(lines[i])) i += 1;
      i -= 1;
      if (!inserted) {
        out.push(replacement);
        inserted = true;
      }
      continue;
    }
    out.push(lines[i]);
  }
  return out.join('\n');
}

function duplicateLabeledBullet(text, label) {
  const lines = text.split('\n');
  const start = lines.findIndex((line) => line.startsWith(`- **${label}:**`));
  assert.notEqual(start, -1, `missing ${label} bullet`);
  let end = start + 1;
  while (end < lines.length && /^\s{2,}\S/.test(lines[end])) end += 1;
  const block = lines.slice(start, end);
  return [...lines.slice(0, end), ...block, ...lines.slice(end)].join('\n');
}

test('workspace layouts, missing inputs, and non-git repositories fail closed', async (t) => {
  await t.test('parent workspace passes', (st) => {
    expectPass(createWorkspace(st));
  });
  await t.test('agent CI workspace layout passes and does not scan an ungitted parent', (st) => {
    const ws = createWorkspace(st, { parentGit: false });
    writeFile(ws.root, 'broken-parent.md', '# Broken\n\n[missing](nope.md)\n');
    expectPass(ws);
  });
  await t.test('missing web-deploy-env sibling fails', (st) => {
    const ws = createWorkspace(st);
    fs.rmSync(ws.webdeploy, { recursive: true, force: true });
    expectFail(ws, /web-deploy-env/);
  });
  await t.test('missing agent-dev-env fails', (st) => {
    const ws = createWorkspace(st);
    fs.rmSync(ws.toolkit, { recursive: true, force: true });
    expectFail(ws, /agent-dev-env/);
  });
  await t.test('non-git toolkit fails', (st) => {
    const ws = createWorkspace(st);
    fs.rmSync(path.join(ws.toolkit, '.git'), { recursive: true, force: true });
    expectFail(ws, /not a Git repository/);
  });
});

test('cross-repository links resolve and validate anchors', async (t) => {
  const ws = createWorkspace(t);
  writeFile(ws.webdeploy, 'docs/target.md', '# Target\n\n## Section One\n');
  addTracked(ws.root, 'docs/index.md', '# Index\n\n[target](../web-deploy-env/docs/target.md#section-one)\n');
  expectPass(ws);
  writeFile(ws.webdeploy, 'docs/target.md', '# Target\n\n## Section One\n');
  mutateFile(path.join(ws.root, 'docs/index.md'), '# Index\n\n[target](../web-deploy-env/docs/target.md#missing)\n');
  expectFail(ws, /missing anchor #missing/);
});

test('dependency docs must not link into parent-owned project files', async (t) => {
  const ws = createWorkspace(t);
  addTracked(ws.root, 'docs/parent.md', '# Parent\n');
  const webLink = writeFile(
    ws.webdeploy,
    'docs/parent-link.md',
    '# Dependency\n\n[parent](../../docs/parent.md)\n',
  );
  expectFail(ws, /dependency docs must not link into parent project files/);
  fs.rmSync(webLink);
  writeFile(
    ws.toolkit,
    'docs/parent-link.md',
    '# Dependency\n\n[parent](../../docs/parent.md)\n',
  );
  expectFail(ws, /dependency docs must not link into parent project files/);
  fs.rmSync(path.join(ws.toolkit, 'docs/parent-link.md'));
  expectPass(ws);
});

test('git discovery includes untracked Markdown, excludes ignored files, and skips symlinks', async (t) => {
  const ws = createWorkspace(t);
  writeFile(ws.root, 'docs/untracked.md', '# U\n\n[bad](missing.md)\n');
  expectFail(ws, /missing local target/);
  writeFile(ws.root, 'docs/untracked.md', '# U\n\n[ok](untracked.md)\n');
  expectPass(ws);
  writeFile(ws.root, 'docs/tmp/bad.md', '# Bad\n\n[bad](missing.md)\n');
  const restoreWeb = mutateFile(
    path.join(ws.webdeploy, 'README.md'),
    '# Web Deploy\n\n[bad](missing.md)\n',
  );
  expectFail(ws, /web-deploy-env\/README\.md:3: missing local target: missing\.md/);
  restoreWeb();
  fs.symlinkSync(path.join(ws.root, 'does-not-exist.md'), path.join(ws.root, 'docs/alias.md'));
  fs.symlinkSync(ws.webdeploy, path.join(ws.root, 'docs/linkdir'));
  git(ws.root, ['add', 'agent-dev-env']);
  expectPass(ws);
  writeFile(ws.toolkit, 'notes/extra.md', '# Extra\n\n[bad](missing.md)\n');
  expectFail(ws, /missing local target/);
});

test('link and anchor edge cases', async (t) => {
  await t.test('slugs, duplicates, casing, encoded paths, tables, directories, non-Markdown, fences, inline code', (st) => {
    const ws = createWorkspace(st);
    addTracked(ws.root, 'docs/headings.md', [
      '# Edge Cases',
      '',
      '## Punctuation: Dots. (Parens) & Ampersands',
      '',
      '## Duplicate',
      '',
      '## Duplicate',
      '',
      '## Fenced',
      '',
      '```md',
      '## Fenced Heading',
      '```',
      '',
    ].join('\n'));
    addTracked(ws.root, 'docs/my file.md', '# My File\n\n## A B\n');
    addTracked(ws.root, 'docs/links.md', [
      '# Links',
      '',
      '[punct](headings.md#punctuation-dots-parens--ampersands)',
      '[dup1](headings.md#duplicate)',
      '[dup2](headings.md#duplicate-1)',
      '[upper](headings.md#DUPLICATE-1)',
      '[encoded](my%20file.md#%41-B)',
      '[fake `[x](missing.md)`](headings.md)',
      '[dir](.)',
      '[nonmd](../.gitignore#whatever)',
      '| [table](headings.md) |',
      '',
      '```md',
      '[ignored](missing.md)',
      '```',
      '',
      'Inline `[not-a-link](missing.md)` is ignored.',
      '',
    ].join('\n'));
    expectPass(ws);
    fs.appendFileSync(path.join(ws.root, 'docs/links.md'), '\n[fenced](headings.md#fenced-heading)\n');
    expectFail(ws, /missing anchor #fenced-heading/);
  });

  await t.test('reference-style links and broken directory targets fail explicitly', (st) => {
    const ws = createWorkspace(st);
    addTracked(ws.root, 'docs/ref.md', '# Ref\n\nSee [text][id].\n\n[id]: ref.md\n');
    expectFail(ws, /reference-style/);
    mutateFile(path.join(ws.root, 'docs/ref.md'), '# Ref\n\n[missingdir](missing-dir/)\n');
    expectFail(ws, /missing local target/);
    mutateFile(path.join(ws.root, 'docs/ref.md'), '# Ref\n\n[escape](../../../outside.md)\n');
    expectFail(ws, /escapes workspace/);
  });
});

test('section reference forms resolve and report stale, ambiguous, and named refs', async (t) => {
  await t.test('all supported positive forms resolve', (st) => {
    const ws = createWorkspace(st);
    addTracked(ws.root, 'docs/sub/ref-target.md', [
      '# Target',
      '',
      '## 1. Alpha',
      '',
      '### 1.1 Sub',
      '',
      '## 2. Beta',
      '',
    ].join('\n'));
    addTracked(ws.root, 'docs/unique-target.md', '# Unique\n\n## 1. Only\n');
    addTracked(ws.root, 'docs/sub/ref-source.md', [
      '# Source',
      '',
      '## 1. Local',
      '',
      'See §1.',
      '',
      '- inline `ref-target.md` §1.1',
      '- plain ref-target.md §2',
      '- link-then [target](ref-target.md) §1',
      '- link-text [ref-target.md §2](ref-target.md#2-beta)',
      '- link-then [text](ref-target.md) §1.1',
      '- basename unique-target.md §1',
      '- named [README.md §Full Flow](../../agent-dev-env/README.md#full-flow)',
      '',
      '- `ref-target.md` §1 and §2',
      '',
    ].join('\n'));
    expectPass(ws);
  });

  await t.test('stale dotted, standalone named, ambiguous basename, and template refs fail', (st) => {
    const ws = createWorkspace(st);
    const source = addTracked(ws.root, 'docs/ref-source.md', [
      '# Source',
      '',
      '## 1. Local',
      '',
      'See §1 and ref-target.md §2.',
      '',
    ].join('\n'));
    addTracked(ws.root, 'docs/ref-target.md', '# Target\n\n## 1. Alpha\n\n## 2. Beta\n');
    expectPass(ws);
    const restore = mutateFile(source, (text) => `${text}\nref-target.md §2.9\n`);
    expectFail(ws, /unresolved section reference §2\.9/);
    restore();
    const restoreNamed = mutateFile(source, (text) => `${text}\nSee §Full Flow.\n`);
    expectFail(ws, /named section reference/);
    restoreNamed();
    addTracked(ws.root, 'docs/a/dup.md', '# A\n\n## 1. X\n');
    addTracked(ws.root, 'docs/b/dup.md', '# B\n\n## 1. Y\n');
    const restoreDup = mutateFile(source, (text) => `${text}\ndup.md §1\n`);
    expectFail(ws, /ambiguous bare section-reference target/);
    restoreDup();
    const meta = path.join(ws.toolkit, 'rules', 'meta-engineering.md');
    const restoreTemplate = mutateFile(meta, (text) =>
      text.replace('- <completion conditions>',
        '- <completion conditions>\n- template rule `agent-dev-env/rules/agent-artifacts.md` §99'));
    expectFail(ws, /unresolved section reference §99/);
    restoreTemplate();
  });
});

test('shared rule format, exemptions, and rules index sync', async (t) => {
  const ws = createWorkspace(t);
  const validRule = [
    '# Extra Rule',
    '',
    'Intro paragraph that stays short.',
    '',
    '# 1. First',
    '',
    '## 1.1 Sub',
    '',
    '### 1.1.1 Deep',
    '',
    '| Col | Note |',
    '| --- | --- |',
    `| ${'x'.repeat(130)} | table row exempt |`,
    '',
    '```sh',
    '# 1. not a heading',
    `echo "${'y'.repeat(130)}"`,
    '```',
    '',
    `See https://example.test/${'a'.repeat(130)} for a long URL.`,
    '',
    `Use \`${'b'.repeat(120)}\` as a long code token.`,
    '',
  ].join('\n');
  const ruleFile = addIndexedRule(ws, 'extra-rule.md', validRule);
  expectPass(ws);

  const cases = [
    ['missing title', '# 1. First\n', /must start with an unnumbered H1 title/],
    ['heading gap', '# Extra\n\n# 2. Second\n', /H1 section 2 should be 1/],
    ['extra heading level', '# Extra\n\n# 1. One\n\n#### Deep\n', /only H1, H2, and H3/],
    ['frontmatter', '---\nname: x\n---\n# Extra\n', /frontmatter/],
    ['prose over limit', `# Extra\n\n# 1. One\n\n${'word '.repeat(30)}\n`, /prose line exceeds 100/],
  ];
  for (const [name, content, pattern] of cases) {
    const restore = mutateFile(ruleFile, content);
    const result = expectFail(ws, pattern);
    assert.ok(result.stderr.length > 0, name);
    restore();
  }

  const rulesPath = path.join(ws.toolkit, 'rules', 'rules.md');
  const restoreMissing = mutateFile(rulesPath, (text) =>
    text.split('\n').filter((line) => !line.startsWith('| `extra-rule.md` |')).join('\n'));
  expectFail(ws, /rules index is missing 'extra-rule\.md'/);
  restoreMissing();

  const restoreExtra = mutateFile(rulesPath, (text) =>
    text.replace('\n\nProject rules live in the project', '\n| `unknown-rule.md` | extra |\n\nProject rules live in the project'));
  expectFail(ws, /rules index lists unknown rule 'unknown-rule\.md'/);
  restoreExtra();

  addIndexedRule(ws, 'extra-standards.md', validRule);
  expectFail(ws, /shared rule filename must not use the '-standards\.md' suffix/);
});

test('skill template, artifact pointer, role label, and announcement ownership checks', async (t) => {
  await t.test('frontmatter, name, sections, and H3 placement failures', (st) => {
    const ws = createWorkspace(st);
    const skill = path.join(ws.toolkit, 'skills', 'explore-code', 'SKILL.md');
    let restore = mutateFile(skill, (text) => text.replace('---\n', ''));
    expectFail(ws, /frontmatter/);
    restore();
    restore = mutateFile(skill, (text) => text.replace('name: explore-code', 'name: explore_code'));
    expectFail(ws, /invalid kebab-case|does not match/);
    restore();
    restore = mutateFile(skill, (text) => text.replace('## When to use me', '## When to use'));
    expectFail(ws, /skill H2 sections must be exactly/);
    restore();
    restore = mutateFile(skill, (text) =>
      text.replace('## Execution Rules\n', '## Execution Rules\n\n### Not a phase\n'));
    expectFail(ws, /H3 subsections must match/);
    restore();
    restore = mutateFile(skill, (text) =>
      text.replace('## What I do\n', '## What I do\n\n### Phase 1: Wrong place\n'));
    expectFail(ws, /allowed only inside Execution Rules/);
    restore();
  });

  await t.test('artifact pointer and model role checks', (st) => {
    const ws = createWorkspace(st);
    const audit = path.join(ws.toolkit, 'skills', 'audit-change', 'SKILL.md');
    let restore = mutateFile(audit, (text) =>
      replaceLabeledBullet(text, 'Working artifacts',
        '- **Working artifacts:** maintain the audit report under\n  `agent-dev-env/rules/agent-artifacts.md` §4.'));
    expectFail(ws, /must mark the requirement as a hard constraint/);
    restore();

    const verify = path.join(ws.toolkit, 'skills', 'verify-ui', 'SKILL.md');
    restore = mutateFile(verify, (text) => replaceLabeledBullet(text, 'Model role', '- **Model role:** wizard-selected.'));
    expectFail(ws, /model role must name one of/);
    restore();
    restore = mutateFile(verify, (text) =>
      replaceLabeledBullet(text, 'Model role', '- **Model role:** primary reasoning model with 200k+ context.'));
    expectFail(ws, /restates model-role characteristic/);
    restore();
  });

  await t.test('announcement markers may appear only in rules.md', (st) => {
    const ws = createWorkspace(st);
    const skill = path.join(ws.toolkit, 'skills', 'explore-code', 'SKILL.md');
    const restore = mutateFile(skill, (text) =>
      `${text}\n\`\`\`md\n**Operator announcement:** Skill: <skill-id> | Rules: <selected-rules>\n\`\`\`\n`);
    expectFail(ws, /may appear only in rules\.md owner/);
    restore();
  });

  await t.test('checker-vs-owner drift fails', (st) => {
    const ws = createWorkspace(st);
    const rules = path.join(ws.toolkit, 'rules', 'rules.md');
    const restore = mutateFile(rules, (text) =>
      text.replace('Skill: <skill-id> | Rules: <selected-rules>', 'Skill: <id> | Rules: <rules>'));
    expectFail(ws, /marker|format|label|Operator Announcements/i);
    restore();
  });
});

test('artifact pointer structure checks', async (t) => {
  const ws = createWorkspace(t);
  const verify = path.join(ws.toolkit, 'skills', 'verify-ui', 'SKILL.md');
  const pointer = '- **Working artifacts:** **hard constraint** — when persisted, maintain the\n  verification note at `docs/tmp/YYYY-MM-DDTHHMMSSZ-<topic>-ui-verification.md`\n  following `agent-dev-env/rules/agent-artifacts.md` §4.';

  let restore = mutateFile(verify, (text) => duplicateLabeledBullet(text, 'Working artifacts'));
  expectFail(ws, /at most one \*\*Working artifacts:\*\* bullet \(found 2\)/);
  restore();

  restore = mutateFile(verify, (text) =>
    replaceLabeledBullet(text, 'Working artifacts',
      '- **Working artifacts:** **hard constraint** — when persisted, maintain the\n  verification note at `docs/tmp/YYYY-MM-DDTHHMMSSZ-<topic>-ui-verification.md` following agent-artifacts.md.'));
  expectFail(ws, /must reference agent-artifacts\.md §4/);
  restore();

  restore = mutateFile(verify, (text) =>
    replaceLabeledBullet(text, 'Working artifacts',
      '- **Working artifacts:** when persisted, maintain the verification note at\n  `docs/tmp/YYYY-MM-DDTHHMMSSZ-<topic>-ui-verification.md` following\n  `agent-dev-env/rules/agent-artifacts.md` §4.'));
  expectFail(ws, /must mark the requirement as a hard constraint/);
  restore();

  restore = mutateFile(verify, (text) =>
    removeLabeledBullet(text, 'Working artifacts').replace(
      '## What I do\n', `## What I do\n${pointer}\n`));
  expectFail(ws, /must be in the Execution Rules preamble before the first phase/);
  restore();

  restore = mutateFile(verify, (text) =>
    removeLabeledBullet(text, 'Working artifacts').replace(
      '### Phase 1: Prepare\n', `### Phase 1: Prepare\n${pointer}\n`));
  expectFail(ws, /must be in the Execution Rules preamble before the first phase/);
  restore();

  restore = mutateFile(verify, (text) =>
    `${text}\n\`\`\`md\n${pointer}\n\`\`\`\n`);
  expectPass(ws);
  restore();

  restore = mutateFile(verify, (text) =>
    text.replace('- Record durable selector or flakiness findings in the verification note.',
      '- Record durable selector or flakiness findings in `docs/tmp/example.md`.'));
  expectFail(ws, /artifact path may appear only in the \*\*Working artifacts:\*\* bullet/);
  restore();

  const meta = path.join(ws.toolkit, 'rules', 'meta-engineering.md');
  restore = mutateFile(meta, (text) =>
    text.replace('when the skill persists a working document,',
      'when a skill keeps a document,'));
  expectFail(ws, /template is missing the conditional Working artifacts §4 hard-constraint bullet/);
  restore();

  restore = mutateFile(meta, (text) =>
    text.replace('**hard constraint** — when the skill persists a working document,',
      'when the skill persists a working document,'));
  expectFail(ws, /template is missing the conditional Working artifacts §4 hard-constraint bullet/);
  restore();
});

test('canonical config validation is explicit and ignores opencode-stripped.json', async (t) => {
  const ws = createWorkspace(t);
  const configPath = path.join(ws.toolkit, '.devcontainer', 'base', 'opencode.json');
  writeFile(ws.toolkit, '.devcontainer/base/opencode-stripped.json', '{not json');
  expectPass(ws);

  const restoreGlob = mutateFile(configPath, (text) => {
    const config = JSON.parse(text);
    config.instructions.push('rules/*.md');
    return JSON.stringify(config, null, 2);
  });
  expectFail(ws, /must not be a glob/);
  restoreGlob();

  const restoreMissing = mutateFile(configPath, (text) => {
    const config = JSON.parse(text);
    config.instructions = config.instructions.filter((entry) => entry !== 'agent-dev-env/rules/rules.md');
    return JSON.stringify(config, null, 2);
  });
  expectFail(ws, /must include 'agent-dev-env\/rules\/rules\.md'/);
  restoreMissing();

  const restoreEmpty = mutateFile(configPath, (text) => {
    const config = JSON.parse(text);
    config.instructions = [];
    return JSON.stringify(config, null, 2);
  });
  expectFail(ws, /non-empty/);
  restoreEmpty();
  expectPass(ws);
});

test('parent project rule index matches rules/*.md', async (t) => {
  const ws = createWorkspace(t);
  addTracked(ws.root, 'rules/alpha.md', '# Alpha\n');
  addTracked(ws.root, 'rules/beta.md', '# Beta\n');
  const agents = addTracked(ws.root, 'AGENTS.md', [
    '# Project Agent Instructions',
    '',
    '## Project Rules',
    '',
    '| Rule | Purpose |',
    '| --- | --- |',
    '| [alpha.md](rules/alpha.md) | Alpha |',
    '| [beta.md](rules/beta.md) | Beta |',
    '',
  ].join('\n'));
  expectPass(ws);

  let restore = mutateFile(agents, (text) => text.replace('| [beta.md](rules/beta.md) | Beta |\n', ''));
  expectFail(ws, /project rules index is missing 'rules\/beta\.md'/);
  restore();

  restore = mutateFile(agents, (text) => `${text}| [gamma.md](rules/gamma.md) | Extra |\n`);
  expectFail(ws, /project rules index lists unknown rule 'rules\/gamma\.md'/);
  restore();

  restore = mutateFile(agents, (text) =>
    text.replace('| [beta.md](rules/beta.md) | Beta |',
      '| [beta.md](rules/beta.md) | Beta |\n| [alpha.md](rules/alpha.md) | Again |'));
  expectFail(ws, /project rules index lists 'rules\/alpha\.md' more than once/);
  restore();

  restore = mutateFile(agents, (text) => text.replace('## Project Rules', '## Rules'));
  expectFail(ws, /missing the '## Project Rules' rule index section/);
  restore();
  expectPass(ws);
});

test('checker constants derive from live owner files', () => {
  const parentRoot = path.dirname(REPO_ROOT);
  const contracts = deriveContracts(parentRoot, REPO_ROOT);
  assert.deepEqual(contracts.templateSections, ['What I do', 'When to use me', 'Execution Rules']);
  assert.deepEqual(contracts.roleLabels, [
    'primary reasoning',
    'code-optimized',
    'operator-selected',
    'critics',
  ]);
  assert.equal(contracts.announcementLabel, '**Operator announcement:**');
  assert.equal(contracts.announcementFormat, 'Skill: <skill-id> | Rules: <selected-rules>');
  assert.ok(ANNOUNCEMENT_LABEL_PATTERN.test(contracts.announcementLabel));
  assert.ok(ANNOUNCEMENT_FORMAT_PATTERN.test(contracts.announcementFormat));
  assert.deepEqual(contracts.requiredInstructions, ['AGENTS.md', 'agent-dev-env/rules/rules.md']);
  const config = JSON.parse(
    fs.readFileSync(path.join(REPO_ROOT, '.devcontainer', 'base', 'opencode.json'), 'utf8'),
  );
  assert.deepEqual(config.instructions, contracts.requiredInstructions);
  assert.equal(contracts.proseLimit, 100);
  assert.equal(contracts.templatePhaseLiteral, '### Phase N: <name>');
  assert.ok(contracts.phaseHeadingPattern.test('Phase 1: Validate'));
  assert.ok(!contracts.phaseHeadingPattern.test('Not a phase'));
});
