'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const clientLogicSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'client-logic.js'), 'utf8');
const voiceTextSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'voice-text.js'), 'utf8');
const logicSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'opencode-voice-logic.js'), 'utf8');
const adapterSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'opencode-voice.js'), 'utf8');
const appSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'app.js'), 'utf8');
const templateSource = fs.readFileSync(path.join(__dirname, '..', 'templates', 'terminal.html'), 'utf8');

async function flush() {
  await Promise.resolve();
  await Promise.resolve();
  await new Promise((resolve) => setImmediate(resolve));
}

function plain(value) {
  return { ...value };
}

function createHarness(options = {}) {
  const eventSources = [];
  const timers = new Map();
  let nextTimer = 1;
  const paneChangeListeners = [];
  const paneResetListeners = [];

  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.listeners = Object.create(null);
      this.closed = false;
      eventSources.push(this);
    }

    addEventListener(type, listener) {
      (this.listeners[type] || (this.listeners[type] = [])).push(listener);
    }

    emitRaw(type, data) {
      for (const listener of this.listeners[type] || []) {
        listener({ data });
      }
    }

    emit(type, payload) {
      this.emitRaw(type, JSON.stringify(payload));
    }

    close() {
      this.closed = true;
    }
  }

  const paneContext = { bufferOn: false, alternate: true };
  const terminalCalls = {
    executed: [],
    escapes: 0,
    statuses: []
  };
  let sendEscapeResult = true;
  const terminal = {
    executeDictation(transcript, lang, transform) {
      terminalCalls.executed.push({ transcript, lang, transform });
    },
    sendEscape() {
      terminalCalls.escapes += 1;
      return sendEscapeResult;
    },
    showStatus(message, isError) {
      terminalCalls.statuses.push({ message, isError: !!isError });
    },
    getInputContext() {
      return { bufferOn: paneContext.bufferOn, alternate: paneContext.alternate };
    },
    onPaneChange(listener) {
      paneChangeListeners.push(listener);
    },
    onPaneReset(listener) {
      paneResetListeners.push(listener);
    }
  };

  const windowObject = {
    setTimeout(fn, delay) {
      const id = nextTimer;
      nextTimer += 1;
      timers.set(id, { fn, delay });
      return id;
    },
    clearTimeout(id) {
      timers.delete(id);
    },
    EventSource: options.noEventSource ? undefined : FakeEventSource,
    fetch() {
      return Promise.resolve({
        ok: true,
        json: () => Promise.resolve({ skills: ['design-change', 'review-council'] })
      });
    }
  };
  const sandbox = { window: windowObject, console: { debug() {} } };
  const context = vm.createContext(sandbox);
  vm.runInContext(clientLogicSource, context);
  vm.runInContext(voiceTextSource, context);
  vm.runInContext(logicSource, context);
  vm.runInContext(adapterSource, context);

  const RemoteDev = windowObject.RemoteDev;
  const logic = RemoteDev.opencodeVoiceLogic;
  const adapter = RemoteDev.opencodeVoice.create({
    opencodeVoiceLogic: logic,
    voiceText: RemoteDev.voiceText,
    terminal
  });
  assert.ok(adapter, 'adapter did not initialize');

  function makeHost(overrides = {}) {
    return {
      spoken: [],
      statuses: [],
      debugLogs: [],
      takeovers: 0,
      tts: true,
      speak(text) {
        this.spoken.push(text);
      },
      ttsAvailable() {
        return this.tts;
      },
      requestTakeover() {
        this.takeovers += 1;
      },
      setSourceStatus(status) {
        this.statuses.push(status);
      },
      debug(message) {
        this.debugLogs.push(message);
      },
      ...overrides
    };
  }

  return {
    window: windowObject,
    context,
    adapter,
    logic,
    terminal,
    terminalCalls,
    paneContext,
    paneChangeListeners,
    paneResetListeners,
    eventSources,
    timers,
    RemoteDev,
    setSendEscapeResult(value) {
      sendEscapeResult = value;
    },
    setPane(value) {
      for (const listener of paneChangeListeners) {
        listener(value);
      }
    },
    resetPane() {
      for (const listener of paneResetListeners) {
        listener();
      }
    },
    start(hostOptions) {
      const host = makeHost(hostOptions);
      adapter.start(host);
      return host;
    },
    fireTimer(id) {
      const timer = timers.get(id);
      if (!timer) {
        return false;
      }
      timers.delete(id);
      timer.fn();
      return true;
    },
    timersOfDelay(delay) {
      return Array.from(timers.entries())
        .filter(([, timer]) => timer.delay === delay)
        .map(([id, timer]) => ({ id, ...timer }));
    }
  };
}

function formFrame(id = 'frm_1', title = 'Questions') {
  return {
    action: 'open',
    kind: 'form',
    id,
    sessionID: 'ses_1',
    title,
    fields: [{ title: 'Which?', options: [{ label: 'Option A' }] }]
  };
}

function permissionFrame(id = 'per_1') {
  return {
    action: 'open',
    kind: 'permission',
    id,
    sessionID: 'ses_1',
    actionName: 'bash',
    resources: ['pwd']
  };
}

// --- Moved pure helpers ----------------------------------------------------

test('skillCatalogFromPayload validates the catalog boundary', () => {
  const harness = createHarness();
  const logic = harness.logic;
  assert.equal(
    logic.skillCatalogFromPayload({ skills: ['design-change', 'review-council'] }).join(','),
    'design-change,review-council');
  assert.equal(logic.skillCatalogFromPayload({ skills: [] }).length, 0);
  assert.equal(
    logic.skillCatalogFromPayload({ skills: ['a', 2, null, '', 'x'.repeat(65)] }).join(','),
    'a');
  assert.equal(logic.skillCatalogFromPayload({}), null);
  assert.equal(logic.skillCatalogFromPayload({ skills: 'nope' }), null);
  assert.equal(logic.skillCatalogFromPayload(null), null);
  assert.equal(logic.skillCatalogFromPayload('nope'), null);
  assert.doesNotThrow(() => logic.skillCatalogFromPayload(undefined));
});

test('normalizeSkillNames maps exact registered IDs before the word skill', () => {
  const logic = createHarness().logic;
  const skills = ['design-change', 'review-council'];
  assert.equal(logic.normalizeSkillNames('design change skill', skills), 'design-change skill');
  assert.equal(logic.normalizeSkillNames('review council skill', skills), 'review-council skill');
  assert.equal(
    logic.normalizeSkillNames('please use the design change skill to review this', skills),
    'please use the design-change skill to review this');
  assert.equal(logic.normalizeSkillNames('Design Change Skill', skills), 'design-change Skill');
  assert.equal(logic.normalizeSkillNames('design   change skill', skills), 'design-change skill');
  assert.equal(logic.normalizeSkillNames('(design change skill)', skills), '(design-change skill)');
  assert.equal(logic.normalizeSkillNames('"design change skill"', skills), '"design-change skill"');
  assert.equal(
    logic.normalizeSkillNames('design change skill, then review council skill.', skills),
    'design-change skill, then review-council skill.');
});

test('normalizeSkillNames leaves unknown and near-miss phrases alone', () => {
  const logic = createHarness().logic;
  const skills = ['design-change', 'review-council'];
  assert.equal(logic.normalizeSkillNames('design change skills', skills), 'design change skills');
  assert.equal(logic.normalizeSkillNames("design change skill's", skills), "design change skill's");
  assert.equal(logic.normalizeSkillNames('design change skill-set', skills), 'design change skill-set');
  assert.equal(logic.normalizeSkillNames('unknown skill', skills), 'unknown skill');
  assert.equal(logic.normalizeSkillNames('design change', skills), 'design change');
  assert.equal(logic.normalizeSkillNames('design change skill', []), 'design change skill');
  assert.equal(logic.normalizeSkillNames('design change skill', null), 'design change skill');
  assert.equal(logic.normalizeSkillNames('', skills), '');
});

test('normalizeSkillNames is idempotent, order-stable, and non-mutating', () => {
  const logic = createHarness().logic;
  const skills = ['design-change', 'review-council'];
  const once = logic.normalizeSkillNames('design change skill', skills);
  assert.equal(logic.normalizeSkillNames(once, skills), once);

  const overlapping = ['change', 'design-change'];
  assert.equal(logic.normalizeSkillNames('design change skill', overlapping), 'design-change skill');
  assert.equal(logic.normalizeSkillNames('change skill', overlapping), 'change skill');

  const catalog = ['review-council', 'design-change'];
  logic.normalizeSkillNames('design change skill', catalog);
  assert.equal(catalog.join(','), 'review-council,design-change');

  assert.equal(
    logic.normalizeSkillNames('design change skill', ['design-change', 42, null, '', 'x'.repeat(65)]),
    'design-change skill');
});

test('promptSpeechText renders form title, fields, descriptions, options, and custom free text', () => {
  const speech = createHarness().logic.promptSpeechText({
    action: 'open',
    kind: 'form',
    id: 'frm_1',
    sessionID: 'ses_1',
    title: 'Questions',
    fields: [{
      key: 'q0',
      title: 'Which features?',
      description: 'Select all that apply.',
      type: 'multiselect',
      custom: true,
      options: [
        { label: 'Alpha', description: 'First' },
        { label: 'Beta' }
      ]
    }]
  });
  assert.equal(speech,
    'Questions. Which features? Select all that apply. Multiple choices are allowed. ' +
    'Option 1: Alpha. First. Option 2: Beta. You can type your own answer.');
});

test('promptSpeechText renders permission action, resources, message, and choices', () => {
  const logic = createHarness().logic;
  const base = {
    action: 'open',
    kind: 'permission',
    id: 'per_1',
    sessionID: 'ses_1',
    actionName: 'bash',
    resources: ['git status', 'pwd'],
    message: 'Allow running commands?'
  };
  assert.equal(logic.promptSpeechText({ ...base, alwaysAllow: true }),
    'Permission requested: bash. Resources: git status, pwd. ' +
    'Allow running commands? Options: Allow once, Always allow, or Reject.');
  assert.equal(logic.promptSpeechText({ ...base, resources: ['git status'], message: '' }),
    'Permission requested: bash. Resource: git status. Options: Allow once, or Reject.');
});

test('promptSpeechText ignores close/malformed frames and sanitizes or bounds content', () => {
  const logic = createHarness().logic;
  assert.equal(logic.promptSpeechText(null), '');
  assert.equal(logic.promptSpeechText({ action: 'closed', kind: 'form', id: 'frm_1', sessionID: 's' }), '');
  assert.equal(logic.promptSpeechText({ action: 'open', kind: 'form', id: '', sessionID: 's' }), '');
  assert.equal(logic.promptSpeechText({ action: 'open', kind: 'other', id: 'x', sessionID: 's' }), '');
  assert.equal(logic.promptSpeechText({ action: 'open', kind: 'form', id: 'f', sessionID: 's', title: '\u001b[31m' }), 'OpenCode question.');

  const escaped = logic.promptSpeechText({
    action: 'open',
    kind: 'form',
    id: 'f',
    sessionID: 's',
    title: '\u001b[31mRed\u001b[0m\u0007',
    fields: [{ title: 'Pick', options: [{ label: '\u001b]0;title\u0007Alpha' }] }]
  });
  assert.equal(escaped, 'Red. Pick. Option 1: Alpha.');
  assert.doesNotMatch(escaped, /[\u0000-\u001f\u007f-\u009f]/);

  const fields = [];
  for (let index = 1; index <= 20; index += 1) {
    fields.push({ title: 'Field ' + index });
  }
  const options = [];
  for (let index = 1; index <= 30; index += 1) {
    options.push({ label: 'Choice' + index });
  }
  fields[0].options = options;
  fields[0].title = 'x'.repeat(800);
  const bounded = logic.promptSpeechText({
    action: 'open', kind: 'form', id: 'f', sessionID: 's', title: 'Many', fields
  });
  assert.ok(bounded.length <= 4000);
  assert.ok(!bounded.includes('Field 17'), 'field cap exceeded');
  assert.ok(bounded.includes('Option 24: Choice24'), 'last allowed option missing');
  assert.ok(!bounded.includes('Option 25'), 'option cap exceeded');
  assert.ok(!bounded.includes('x'.repeat(501)), 'field text cap exceeded');
});

test('promptRoute classifies prompt dictation only for the active OpenCode pane outside Buffer', () => {
  const logic = createHarness().logic;
  const form = { action: 'open', kind: 'form', id: 'frm_1', sessionID: 's' };
  const permission = { action: 'open', kind: 'permission', id: 'per_1', sessionID: 's' };
  const openCode = { opencode: true, buffer: false };
  assert.equal(logic.promptRoute(form, openCode), 'dismiss-form');
  assert.equal(logic.promptRoute(permission, openCode), 'hold-permission');
  assert.equal(logic.promptRoute(form, { opencode: false, buffer: false }), 'pass');
  assert.equal(logic.promptRoute(permission, { opencode: false, buffer: false }), 'pass');
  assert.equal(logic.promptRoute(form, { opencode: true, buffer: true }), 'pass');
  assert.equal(logic.promptRoute(permission, { opencode: true, buffer: true }), 'pass');
  assert.equal(logic.promptRoute({ ...form, action: 'closed' }, openCode), 'pass');
  assert.equal(logic.promptRoute({ ...form, kind: 'other' }, openCode), 'pass');
  assert.equal(logic.promptRoute({ ...form, id: '' }, openCode), 'pass');
  assert.equal(logic.promptRoute({ ...form, sessionID: '' }, openCode), 'pass');
  assert.equal(logic.promptRoute(null, openCode), 'pass');
  assert.equal(logic.promptRoute(form, null), 'pass');
});

test('frame validators centralize the SSE acceptance contract', () => {
  const logic = createHarness().logic;
  const validFrame = logic.normalizePromptFrame(formFrame());
  assert.ok(validFrame);
  assert.equal(validFrame.id, 'frm_1');
  assert.equal(logic.normalizePromptFrame({ action: 'open', kind: 'form', id: '', sessionID: 's' }), null);
  assert.equal(logic.normalizePromptFrame({ action: 'other', kind: 'form', id: 'f', sessionID: 's' }), null);
  assert.equal(logic.normalizePromptFrame({ action: 'open', kind: 'other', id: 'f', sessionID: 's' }), null);
  assert.equal(logic.normalizeTextFrame({ sessionID: 's', messageID: 'm' }).sessionID, 's');
  assert.equal(logic.normalizeTextFrame({ sessionID: '', messageID: 'm' }), null);
  assert.equal(logic.normalizeTextFrame(null), null);
  assert.equal(logic.normalizeStatusState({ state: 'waiting' }), 'waiting');
  assert.equal(logic.normalizeStatusState({ state: 5 }), '');
  assert.equal(logic.normalizeStatusState(null), '');
});

// --- Adapter lifecycle and frames -----------------------------------------

test('source start opens the SSE stream and updates source status', () => {
  const harness = createHarness();
  const host = harness.start();
  assert.equal(harness.eventSources.length, 1);
  assert.equal(harness.eventSources[0].url, '/api/voice/stream');
  assert.deepEqual(host.statuses.map(plain), [{ state: 'connecting', noteText: '' }]);

  const source = harness.eventSources[0];
  source.emit('status', { state: 'waiting' });
  assert.deepEqual(plain(host.statuses[host.statuses.length - 1]), {
    state: 'waiting',
    noteText: 'Voice on; waiting for the OpenCode service'
  });
  source.onopen();
  assert.deepEqual(plain(host.statuses[host.statuses.length - 1]), { state: 'open', noteText: '' });
  source.onerror();
  assert.deepEqual(plain(host.statuses[host.statuses.length - 1]), {
    state: 'waiting',
    noteText: 'Voice on; waiting for the OpenCode service'
  });
  assert.equal(source.closed, false);

  harness.adapter.start(host);
  assert.equal(harness.eventSources.length, 1, 'second start must not duplicate the stream');
});

test('unsupported EventSource reports the existing notices and does not throw', () => {
  const ttsHarness = createHarness({ noEventSource: true });
  const ttsHost = ttsHarness.start();
  assert.equal(ttsHarness.eventSources.length, 0);
  assert.deepEqual(plain(ttsHost.statuses[ttsHost.statuses.length - 1]), {
    state: 'notice',
    noteText: 'Reading replies is unavailable in this browser.'
  });

  const dictationHarness = createHarness({ noEventSource: true });
  const dictationHost = dictationHarness.start({ tts: false });
  assert.deepEqual(plain(dictationHost.statuses[dictationHost.statuses.length - 1]), {
    state: 'notice',
    noteText: 'Prompt-aware dictation is unavailable in this browser.'
  });
});

test('text frames speak sentence streams and ignore malformed deltas', () => {
  const harness = createHarness();
  const host = harness.start();
  const source = harness.eventSources[0];

  source.emit('text', {
    event: 'delta', sessionID: 's1', messageID: 'm1', ordinal: 0,
    delta: 'First sentence. Second sentence.'
  });
  source.emit('text', {
    event: 'ended', sessionID: 's1', messageID: 'm1', ordinal: 0
  });
  assert.deepEqual(host.spoken, ['First sentence.', 'Second sentence.']);

  source.emit('text', { event: 'delta', sessionID: 's1', messageID: 'm2', ordinal: 0, delta: 7 });
  source.emit('text', { event: 'ended', sessionID: 's1', messageID: 'm2', ordinal: 0 });
  assert.deepEqual(host.spoken, ['First sentence.', 'Second sentence.']);

  source.emitRaw('text', '{not json');
  source.emit('text', { event: 'delta', delta: 'missing ids' });
  assert.deepEqual(host.spoken, ['First sentence.', 'Second sentence.']);
});

test('message streams are bounded and cleared by SSE open, not by session', () => {
  const harness = createHarness();
  const host = harness.start();
  const source = harness.eventSources[0];

  source.emit('text', { event: 'delta', sessionID: 's1', messageID: 'm1', ordinal: 0, delta: 'Hello' });
  source.emit('session', { sessionID: 's2' });
  source.emit('text', { event: 'delta', sessionID: 's1', messageID: 'm1', ordinal: 0, delta: ' world.' });
  source.emit('text', { event: 'ended', sessionID: 's1', messageID: 'm1', ordinal: 0 });
  assert.deepEqual(host.spoken, ['Hello world.'], 'session must not clear message streams');

  source.emit('text', { event: 'delta', sessionID: 's1', messageID: 'old', ordinal: 0, delta: 'Old text no punctuation' });
  source.onopen();
  source.emit('text', { event: 'ended', sessionID: 's1', messageID: 'old', ordinal: 0 });
  assert.deepEqual(host.spoken, ['Hello world.'], 'open must clear message streams');
  source.emit('text', { event: 'delta', sessionID: 's1', messageID: 'new', ordinal: 0, delta: 'New.' });
  source.emit('text', { event: 'ended', sessionID: 's1', messageID: 'new', ordinal: 0 });
  assert.deepEqual(host.spoken, ['Hello world.', 'New.']);

  const capHarness = createHarness();
  const capHost = capHarness.start();
  const capSource = capHarness.eventSources[0];
  for (let index = 0; index < 65; index += 1) {
    capSource.emit('text', {
      event: 'delta', sessionID: 's1', messageID: 'm' + index,
      ordinal: 0, delta: 'pending ' + index
    });
  }
  capSource.emit('text', { event: 'ended', sessionID: 's1', messageID: 'm0', ordinal: 0 });
  assert.deepEqual(capHost.spoken, [], 'oldest stream should have been pruned');
});

test('prompt open frames speak once and close allows the same id to speak again', () => {
  const harness = createHarness();
  const host = harness.start();
  const source = harness.eventSources[0];
  const frame = formFrame();

  source.emit('prompt', frame);
  assert.equal(host.spoken.length, 1);
  source.emit('prompt', frame);
  assert.equal(host.spoken.length, 1);

  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_1', sessionID: 'ses_1' });
  source.emit('prompt', frame);
  assert.equal(host.spoken.length, 2);

  source.emitRaw('prompt', '{bad');
  source.emit('prompt', { action: 'open', kind: 'form', id: '', sessionID: 'ses_1' });
  assert.equal(host.spoken.length, 2);
});

test('dictation-only sources track prompts without speaking them', () => {
  const harness = createHarness();
  const host = harness.start({ tts: false });
  const source = harness.eventSources[0];
  source.emit('prompt', formFrame());
  assert.deepEqual(host.spoken, []);
  harness.setPane(true);
  harness.adapter.dictate('held', 'en-US');
  assert.equal(harness.terminalCalls.escapes, 1);
  assert.equal(harness.terminalCalls.executed.length, 0);
});

test('replaced requests takeover and stop ignores late SSE callbacks', async () => {
  const harness = createHarness();
  const host = harness.start();
  const source = harness.eventSources[0];
  source.emit('prompt', formFrame());
  source.emit('replaced', {});
  assert.equal(host.takeovers, 1);

  const statusesBefore = host.statuses.length;
  const spokenBefore = host.spoken.length;
  harness.adapter.stop();
  assert.equal(source.closed, true);
  source.onopen();
  source.onerror();
  source.emit('status', { state: 'waiting' });
  source.emit('text', {
    event: 'delta', sessionID: 's', messageID: 'm', ordinal: 0, delta: 'Late.'
  });
  source.emit('prompt', formFrame('late'));
  source.emit('replaced', {});
  await flush();
  assert.equal(host.statuses.length, statusesBefore);
  assert.equal(host.spoken.length, spokenBefore);
  assert.equal(host.takeovers, 1);
});

test('session, stream error, stop, and close clear prompt routing as today', () => {
  const harness = createHarness();
  const host = harness.start();
  const source = harness.eventSources[0];
  harness.setPane(true);

  source.emit('prompt', formFrame());
  harness.adapter.dictate('held before session', 'en-US');
  assert.equal(harness.terminalCalls.escapes, 1);
  source.emit('session', { sessionID: 'ses_2' });
  assert.ok(harness.terminalCalls.statuses.some((entry) =>
    entry.message === 'OpenCode prompt state cleared — held dictation was not sent.'));
  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_1', sessionID: 'ses_1' });
  assert.equal(harness.terminalCalls.executed.length, 0);

  source.emit('prompt', formFrame('frm_2'));
  harness.adapter.dictate('held before error', 'en-US');
  const statusesBefore = harness.terminalCalls.statuses.length;
  source.onerror();
  assert.ok(harness.terminalCalls.statuses.length > statusesBefore);
  assert.equal(source.closed, false);
  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_2', sessionID: 'ses_1' });
  assert.equal(harness.terminalCalls.executed.length, 0);

  source.emit('prompt', formFrame('frm_3'));
  harness.adapter.dictate('held before stop', 'en-US');
  harness.adapter.stop();
  assert.equal(source.closed, true);
  assert.ok(harness.terminalCalls.statuses.some((entry) =>
    entry.message === 'OpenCode prompt state cleared — held dictation was not sent.'));
  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_3', sessionID: 'ses_1' });
  assert.equal(harness.terminalCalls.executed.length, 0);
});

// --- Pane gate, skills, and dictation routing ------------------------------

test('OpenCode pane gate controls skill normalization and refreshes the catalog', async () => {
  const harness = createHarness();
  const fetches = [];
  harness.window.fetch = function (url, options) {
    fetches.push({ url, options });
    return Promise.resolve({
      ok: true,
      json: () => Promise.resolve({ skills: ['design-change', 'review-council'] })
    });
  };
  const host = harness.start();
  assert.equal(fetches.length, 0);

  harness.setPane(false);
  assert.equal(fetches.length, 0);
  harness.setPane(true);
  assert.equal(fetches.length, 1);
  assert.equal(fetches[0].url, '/api/skills');
  assert.equal(fetches[0].options.credentials, 'same-origin');
  assert.equal(fetches[0].options.cache, 'no-store');
  await flush();

  harness.adapter.dictate('design change skill', 'en-US');
  const gated = harness.terminalCalls.executed.pop();
  assert.ok(gated && typeof gated.transform === 'function');
  assert.equal(gated.transform('design change skill'), 'design-change skill');

  harness.paneContext.alternate = false;
  harness.adapter.dictate('design change skill', 'en-US');
  assert.equal(harness.terminalCalls.executed.pop().transform, null);

  harness.paneContext.alternate = true;
  harness.paneContext.bufferOn = true;
  harness.adapter.dictate('design change skill', 'en-US');
  const buffered = harness.terminalCalls.executed.pop();
  assert.ok(buffered && typeof buffered.transform === 'function',
    'Buffer mode still normalizes skills while the OpenCode pane gate is armed');
  assert.equal(buffered.transform('design change skill'), 'design-change skill');
  harness.paneContext.bufferOn = false;

  harness.adapter.onVoiceStarted();
  assert.equal(fetches.length, 2);
  await flush();
  harness.adapter.onVisibilityVisible();
  assert.equal(fetches.length, 3);
  await flush();

  harness.setPane(false);
  harness.adapter.onVoiceStarted();
  harness.adapter.onVisibilityVisible();
  assert.equal(fetches.length, 3);
  assert.equal(host.spoken.length, 0);
});

test('pane reset clears only the OpenCode flag, not active prompts or state', async () => {
  const harness = createHarness();
  const host = harness.start();
  const source = harness.eventSources[0];
  harness.setPane(true);
  await flush();
  source.emit('prompt', formFrame());
  harness.adapter.dictate('held', 'en-US');
  assert.equal(harness.terminalCalls.escapes, 1);

  harness.resetPane();
  harness.adapter.dictate('after reset', 'en-US');
  const afterReset = harness.terminalCalls.executed.pop();
  assert.equal(afterReset.transcript, 'after reset');
  assert.equal(afterReset.transform, null);

  harness.setPane(true);
  await flush();
  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_1', sessionID: 'ses_1' });
  assert.deepEqual(
    harness.terminalCalls.executed.map((entry) => entry.transcript),
    ['held']);

  source.emit('prompt', formFrame('frm_2'));
  harness.adapter.dictate('second held', 'en-US');
  assert.equal(harness.terminalCalls.escapes, 2);
  assert.equal(host.spoken.length, 2);
});

test('a failed skill refresh retries once after five seconds and a new trigger resets the budget', async () => {
  const harness = createHarness();
  let calls = 0;
  harness.window.fetch = function () {
    calls += 1;
    return Promise.reject(new Error('offline'));
  };
  harness.start();
  harness.setPane(true);
  await flush();
  assert.equal(calls, 1);
  let retries = harness.timersOfDelay(5000);
  assert.equal(retries.length, 1);

  harness.fireTimer(retries[0].id);
  await flush();
  assert.equal(calls, 2);
  assert.equal(harness.timersOfDelay(5000).length, 0);

  harness.adapter.onVisibilityVisible();
  await flush();
  assert.equal(calls, 3);
  assert.equal(harness.timersOfDelay(5000).length, 1);
});

test('form dictation dismisses once, holds up to eight segments, and delivers on close', async () => {
  const harness = createHarness();
  const host = harness.start();
  const source = harness.eventSources[0];
  harness.setPane(true);
  await flush();
  source.emit('prompt', formFrame());

  for (let index = 1; index <= 9; index += 1) {
    harness.adapter.dictate('segment ' + index, 'en-US');
  }
  assert.equal(harness.terminalCalls.escapes, 1);
  assert.equal(harness.terminalCalls.executed.length, 0);
  assert.equal(host.spoken.length, 1);

  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_1', sessionID: 'ses_1' });
  assert.deepEqual(
    harness.terminalCalls.executed.map((entry) => entry.transcript),
    ['segment 1', 'segment 2', 'segment 3', 'segment 4', 'segment 5', 'segment 6', 'segment 7', 'segment 8']);
  assert.equal(harness.terminalCalls.executed[0].lang, 'en-US');
  harness.adapter.dictate('after close', 'en-US');
  assert.equal(harness.terminalCalls.executed.length, 9);
});

test('permission prompts hold dictation unless Buffer is on or the pane gate is off', async () => {
  const harness = createHarness();
  harness.start();
  const source = harness.eventSources[0];
  harness.setPane(true);
  await flush();
  source.emit('prompt', permissionFrame());

  harness.adapter.dictate('do not send', 'en-US');
  assert.equal(harness.terminalCalls.escapes, 0);
  assert.equal(harness.terminalCalls.executed.length, 0);
  assert.ok(harness.terminalCalls.statuses.some((entry) =>
    entry.message === 'OpenCode permission prompt is open — choose with keys.'));

  harness.paneContext.bufferOn = true;
  harness.adapter.dictate('buffer text', 'en-US');
  assert.equal(harness.terminalCalls.executed.length, 1);
  assert.equal(harness.terminalCalls.executed[0].transcript, 'buffer text');

  harness.paneContext.bufferOn = false;
  harness.paneContext.alternate = false;
  harness.adapter.dictate('non-tui text', 'en-US');
  assert.equal(harness.terminalCalls.executed.length, 2);

  harness.paneContext.alternate = true;
  harness.resetPane();
  harness.adapter.dictate('gate off text', 'en-US');
  assert.equal(harness.terminalCalls.executed.length, 3);
});

test('a form Escape failure reports an error and holds nothing', async () => {
  const harness = createHarness();
  harness.start();
  const source = harness.eventSources[0];
  harness.setPane(true);
  await flush();
  source.emit('prompt', formFrame());

  harness.setSendEscapeResult(false);
  harness.adapter.dictate('must not hold', 'en-US');
  assert.equal(harness.terminalCalls.escapes, 1);
  assert.equal(harness.terminalCalls.executed.length, 0);
  assert.ok(harness.terminalCalls.statuses.some((entry) =>
    entry.message === 'Could not dismiss the OpenCode prompt.'));

  harness.setSendEscapeResult(true);
  harness.adapter.dictate('held now', 'en-US');
  assert.equal(harness.terminalCalls.escapes, 2);
  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_1', sessionID: 'ses_1' });
  assert.deepEqual(
    harness.terminalCalls.executed.map((entry) => entry.transcript), ['held now']);
});

test('a pending form timeout drops held text and a new dismiss can start', async () => {
  const harness = createHarness();
  harness.start();
  const source = harness.eventSources[0];
  harness.setPane(true);
  await flush();
  source.emit('prompt', formFrame());

  harness.adapter.dictate('timed out', 'en-US');
  const timers = harness.timersOfDelay(2000);
  assert.equal(timers.length, 1);
  harness.fireTimer(timers[0].id);
  assert.ok(harness.terminalCalls.statuses.some((entry) =>
    entry.message === 'The OpenCode prompt did not close — dictated text was not sent.'));

  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_1', sessionID: 'ses_1' });
  assert.equal(harness.terminalCalls.executed.length, 0);

  source.emit('prompt', formFrame('frm_2'));
  harness.adapter.dictate('held again', 'en-US');
  assert.equal(harness.terminalCalls.escapes, 2);
  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_2', sessionID: 'ses_1' });
  assert.deepEqual(
    harness.terminalCalls.executed.map((entry) => entry.transcript), ['held again']);
});

test('released held text re-routes to a newer prompt and stale timeout cannot clear it', async () => {
  const harness = createHarness();
  harness.start();
  const source = harness.eventSources[0];
  harness.setPane(true);
  await flush();

  source.emit('prompt', formFrame('frm_a', 'First'));
  harness.adapter.dictate('held for A', 'en-US');
  const oldTimers = harness.timersOfDelay(2000);
  assert.equal(oldTimers.length, 1);
  const staleTimeout = oldTimers[0].fn;

  source.emit('prompt', formFrame('frm_c', 'Second'));
  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_a', sessionID: 'ses_1' });
  assert.equal(harness.terminalCalls.escapes, 2, 'released text should dismiss the newer form');
  assert.equal(harness.terminalCalls.executed.length, 0);

  // Simulate the old timer callback already being queued when A closed.
  staleTimeout();
  source.emit('prompt', { action: 'closed', kind: 'form', id: 'frm_c', sessionID: 'ses_1' });
  assert.deepEqual(
    harness.terminalCalls.executed.map((entry) => entry.transcript), ['held for A']);
});

test('app.js no longer contains OpenCode prompt/skill policy and the template loads modules in order', () => {
  assert.doesNotMatch(appSource, /promptRoute|promptSpeechText|normalizeSkillNames|skillCatalogFromPayload/);
  assert.doesNotMatch(appSource, /applyVoicePrompt|clearVoicePrompt|refreshDictationSkills/);
  assert.doesNotMatch(appSource, /\/api\/voice\/stream|\/api\/skills/);
  const order = [
    'client-logic.js',
    'opencode-voice-logic.js',
    'app.js',
    'mobile.js',
    'speech-client.js',
    'voice-text.js',
    'voice-core.js',
    'opencode-voice.js',
    'voice.js'
  ];
  let last = -1;
  for (const asset of order) {
    const index = templateSource.indexOf(asset);
    assert.ok(index > last, asset + ' is missing or out of order');
    last = index;
  }
});
