'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const voiceSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'voice.js'), 'utf8');
const voiceTextSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'voice-text.js'), 'utf8');
const clientLogicSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'client-logic.js'), 'utf8');
const templateSource = fs.readFileSync(path.join(__dirname, '..', 'templates', 'terminal.html'), 'utf8');

function createDeferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function flush() {
  await Promise.resolve();
  await Promise.resolve();
  await new Promise((resolve) => setImmediate(resolve));
}

function defaultStatus(overrides = {}) {
  return {
    started: true,
    stt: true,
    interrupt: true,
    tts: true,
    speech: true,
    mode: 'stt',
    speaking: false,
    aec: true,
    notices: [],
    ...overrides
  };
}

function createHarness(options = {}) {
  const toggles = [];
  const created = [];
  const eventSources = [];
  const spoken = [];
  const dictations = [];
  const statuses = [];
  const promptFrames = [];
  let clearPromptCalls = 0;
  const storage = new Map();
  if (options.savedPreference !== undefined) {
    storage.set('rd-voice', options.savedPreference);
  }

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

    emit(type, payload) {
      const listeners = this.listeners[type] || [];
      for (const listener of listeners) {
        listener({ data: JSON.stringify(payload) });
      }
    }

    close() {
      this.closed = true;
    }
  }

  class FakeController {
    constructor(config) {
      this.config = config;
      this.startCount = 0;
      this.stopCount = 0;
      this.speaks = [];
      this.stopSpeakingCount = 0;
      created.push(this);
    }

    start() {
      this.startCount += 1;
      if (options.start) {
        return options.start(this, this.startCount);
      }
      return Promise.resolve(defaultStatus());
    }

    speak(text) {
      const deferred = createDeferred();
      this.speaks.push({ text, deferred });
      spoken.push(text);
      return deferred.promise;
    }

    stopSpeaking() {
      this.stopSpeakingCount += 1;
    }

    stop() {
      this.stopCount += 1;
    }

    status() {
      return defaultStatus();
    }
  }

  const toggle = {
    hidden: true,
    title: '',
    attrs: Object.create(null),
    listeners: Object.create(null),
    setAttribute(name, value) {
      this.attrs[name] = String(value);
    },
    addEventListener(type, listener) {
      (this.listeners[type] || (this.listeners[type] = [])).push(listener);
    },
    click() {
      for (const listener of this.listeners.click || []) {
        listener();
      }
    }
  };
  toggles.push(toggle);

  const body = {
    classList: { contains: (name) => name === 'terminal-body' },
    dataset: { csrf: options.csrf === undefined ? 'csrf-token' : options.csrf }
  };

  const document = {
    hidden: false,
    body,
    listeners: Object.create(null),
    getElementById(id) {
      return id === 'voice-toggle' ? toggle : null;
    },
    addEventListener(type, listener) {
      (this.listeners[type] || (this.listeners[type] = [])).push(listener);
    },
    dispatch(type) {
      for (const listener of this.listeners[type] || []) {
        listener();
      }
    }
  };

  const windowObject = {
    localStorage: {
      getItem(key) {
        return storage.has(key) ? storage.get(key) : null;
      },
      setItem(key, value) {
        storage.set(key, String(value));
      }
    },
    location: { search: options.search || '', hash: '' },
    EventSource: FakeEventSource,
    SpeechClient: {
      version: '1',
      createSpeechController(config) {
        return new FakeController(config);
      }
    },
    RemoteDev: {
      sendDictation(transcript, lang) {
        dictations.push({ transcript, lang });
      },
      showTerminalStatus(message, isError) {
        statuses.push({ message, isError: !!isError });
      },
      applyVoicePrompt(frame) {
        promptFrames.push(frame);
      },
      clearVoicePrompt() {
        clearPromptCalls += 1;
      },
      refreshDictationSkills() {},
      term: { focus() {} }
    }
  };

  const sandbox = {
    window: windowObject,
    document,
    navigator: { language: 'en-US' },
    console: { debug() {} }
  };
  const context = vm.createContext(sandbox);
  vm.runInContext(clientLogicSource, context);
  vm.runInContext(voiceTextSource, context);
  vm.runInContext(voiceSource, context);

  return {
    toggle,
    document,
    context,
    eventSources,
    created,
    spoken,
    dictations,
    statuses,
    promptFrames,
    get clearPromptCalls() {
      return clearPromptCalls;
    },
    storage,
    get controller() {
      return created[0];
    }
  };
}

test('click creates the shared controller with CSRF and wires final dictation', async () => {
  const harness = createHarness();
  assert.equal(harness.toggle.hidden, false);

  harness.toggle.click();
  await flush();

  assert.equal(harness.created.length, 1);
  const controller = harness.controller;
  const config = controller.config;
  assert.equal(config.capabilityUrl, '/api/speech/capability');
  assert.equal(config.capabilityHeaders['X-CSRF-Token'], 'csrf-token');
  assert.equal(config.stt.enabled, true);
  assert.equal(config.interrupt.duringTts, true);
  assert.equal(config.phrases, undefined);
  assert.equal(config.tts.enabled, true);
  assert.equal(config.tts.interrupt, true);
  assert.equal(typeof config.onNotice, 'function');
  assert.equal(controller.startCount, 1);
  assert.equal(harness.toggle.attrs['aria-pressed'], 'true');
  assert.equal(harness.eventSources.length, 1);
  assert.equal(harness.eventSources[0].url, '/api/voice/stream');

  config.stt.onFinal('raw transcript');
  assert.deepEqual(harness.dictations, [{ transcript: 'raw transcript', lang: 'en-US' }]);
});

test('unsupported Opus disables all speech with a notice and no stream', async () => {
  const harness = createHarness({
    start(controller) {
      controller.config.onNotice({
        code: 'opus_capture_unsupported',
        feature: 'stt',
        message: 'Speech recognition requires Opus audio capture.'
      });
      return Promise.resolve(defaultStatus({
        started: false,
        stt: false,
        interrupt: false,
        tts: false,
        speech: false,
        mode: null,
        aec: false
      }));
    }
  });

  harness.toggle.click();
  await flush();

  assert.equal(harness.toggle.attrs['aria-pressed'], 'false');
  assert.equal(harness.storage.get('rd-voice'), '0');
  assert.equal(harness.eventSources.length, 0);
  assert.ok(harness.statuses.some((entry) =>
    entry.isError && entry.message.includes('Opus audio capture')));
  assert.equal(harness.controller.stopCount, 1);
});

test('start failure keeps Voice off and reports the client reason', async () => {
  const harness = createHarness({
    start() {
      return Promise.reject({
        code: 'capability_unavailable',
        message: 'Speech capabilities could not be fetched.'
      });
    }
  });

  harness.toggle.click();
  await flush();

  assert.equal(harness.toggle.attrs['aria-pressed'], 'false');
  assert.equal(harness.storage.get('rd-voice'), '0');
  assert.ok(harness.statuses.some((entry) =>
    entry.isError && entry.message === 'Speech capabilities could not be fetched.'));
  assert.equal(harness.eventSources.length, 0);
});

test('start failure without a client reason reports the generic notice', async () => {
  const harness = createHarness({
    start() {
      return Promise.reject({ code: 'capability_unavailable' });
    }
  });

  harness.toggle.click();
  await flush();

  assert.equal(harness.toggle.attrs['aria-pressed'], 'false');
  assert.equal(harness.storage.get('rd-voice'), '0');
  assert.ok(harness.statuses.some((entry) => entry.isError && entry.message === 'Speech could not start.'));
  assert.equal(harness.eventSources.length, 0);
});

test('streamed text frames speak sequentially through the controller', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();

  const source = harness.eventSources[0];
  source.emit('text', {
    event: 'delta',
    sessionID: 's1',
    messageID: 'm1',
    ordinal: 0,
    delta: 'First sentence. Second sentence.'
  });
  source.emit('text', {
    event: 'ended',
    sessionID: 's1',
    messageID: 'm1',
    ordinal: 0
  });

  const controller = harness.controller;
  assert.deepEqual(harness.spoken, ['First sentence.']);
  controller.speaks[0].deferred.resolve();
  await flush();
  assert.deepEqual(harness.spoken, ['First sentence.', 'Second sentence.']);
  controller.speaks[1].deferred.resolve();
  await flush();
  assert.equal(harness.spoken.length, 2);
});

test('phrase interrupt drops the remaining spoken queue', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();

  const source = harness.eventSources[0];
  source.emit('text', {
    event: 'delta',
    sessionID: 's1',
    messageID: 'm1',
    ordinal: 0,
    delta: 'First sentence. Second sentence.'
  });
  source.emit('text', {
    event: 'ended',
    sessionID: 's1',
    messageID: 'm1',
    ordinal: 0
  });

  const controller = harness.controller;
  assert.deepEqual(harness.spoken, ['First sentence.']);
  controller.config.interrupt.onPhrase({ profile: 'interrupt', id: 'stop', phrase: 'stop' });
  controller.speaks[0].deferred.reject({ code: 'interrupted' });
  await flush();

  assert.deepEqual(harness.spoken, ['First sentence.']);
  assert.ok(harness.statuses.some((entry) => entry.message === 'Reading stopped.'));
});

test('takeover stops speech and resume restarts the controller', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();
  const controller = harness.controller;
  assert.equal(controller.startCount, 1);
  assert.equal(harness.eventSources.length, 1);

  vm.runInContext('window.RemoteDev.voiceTakeover()', harness.context);
  assert.equal(controller.stopCount, 1);
  assert.equal(harness.eventSources[0].closed, true);
  assert.equal(harness.toggle.attrs['aria-pressed'], 'true');
  assert.equal(harness.toggle.title, 'Voice paused: another device took over');

  vm.runInContext('window.RemoteDev.voiceResume()', harness.context);
  await flush();
  assert.equal(controller.startCount, 2);
  assert.equal(harness.eventSources.length, 2);
});

test('hiding the page stops the controller and showing it restarts', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();
  const controller = harness.controller;
  assert.equal(controller.startCount, 1);

  harness.document.hidden = true;
  harness.document.dispatch('visibilitychange');
  assert.equal(controller.stopCount, 1);
  assert.equal(harness.eventSources[0].closed, true);

  harness.document.hidden = false;
  harness.document.dispatch('visibilitychange');
  await flush();
  assert.equal(controller.startCount, 2);
  assert.equal(harness.eventSources.length, 2);
});

test('saved preference starts speech on load', async () => {
  const harness = createHarness({ savedPreference: '1' });
  await flush();
  assert.equal(harness.created.length, 1);
  assert.equal(harness.controller.startCount, 1);
  assert.equal(harness.toggle.attrs['aria-pressed'], 'true');
});

test('dictation-only voice still opens the stream and tracks prompts without speaking', async () => {
  const harness = createHarness({
    start() {
      return Promise.resolve(defaultStatus({ tts: false }));
    }
  });
  harness.toggle.click();
  await flush();

  assert.equal(harness.eventSources.length, 1);
  harness.eventSources[0].emit('prompt', {
    action: 'open',
    kind: 'form',
    id: 'frm_1',
    sessionID: 'ses_1',
    title: 'Questions',
    fields: [{ title: 'Which?', custom: true, options: [{ label: 'A' }] }]
  });
  assert.equal(harness.promptFrames.length, 1);
  assert.equal(harness.spoken.length, 0);
  assert.equal(harness.controller.speaks.length, 0);
});

test('prompt frames update routing state and speak once through the ordered queue', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();
  const source = harness.eventSources[0];
  const frame = {
    action: 'open',
    kind: 'form',
    id: 'frm_1',
    sessionID: 'ses_1',
    title: 'Questions',
    fields: [{
      title: 'Which approach?',
      description: 'Pick one.',
      custom: true,
      options: [{ label: 'Option A' }, { label: 'Option B' }]
    }]
  };

  source.emit('text', {
    event: 'delta',
    sessionID: 'ses_1',
    messageID: 'msg_1',
    ordinal: 0,
    delta: 'Done.'
  });
  source.emit('text', {
    event: 'ended',
    sessionID: 'ses_1',
    messageID: 'msg_1',
    ordinal: 0
  });
  source.emit('prompt', frame);
  assert.equal(harness.promptFrames.length, 1);
  assert.equal(harness.spoken.length, 1);
  assert.equal(harness.spoken[0], 'Done.');

  source.emit('prompt', frame);
  assert.equal(harness.spoken.length, 1);

  const controller = harness.controller;
  controller.speaks[0].deferred.resolve();
  await flush();
  assert.equal(harness.spoken.length, 2);
  assert.match(harness.spoken[1], /^Questions\. Which approach\? Pick one\./);
  assert.match(harness.spoken[1], /Option 1: Option A\./);
  assert.match(harness.spoken[1], /You can type your own answer\./);

  source.emit('prompt', {
    action: 'closed', kind: 'form', id: 'frm_1', sessionID: 'ses_1'
  });
  assert.equal(harness.promptFrames.length, 3);
  assert.equal(harness.spoken.length, 2);
  controller.speaks[1].deferred.resolve();
  await flush();
  assert.equal(harness.spoken.length, 2);
});

test('prompt close permits a new prompt with the same id to speak again', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();
  const source = harness.eventSources[0];
  const frame = {
    action: 'open',
    kind: 'permission',
    id: 'per_1',
    sessionID: 'ses_1',
    actionName: 'bash',
    resources: ['pwd']
  };
  source.emit('prompt', frame);
  assert.equal(harness.spoken.length, 1);
  harness.controller.speaks[0].deferred.resolve();
  await flush();
  source.emit('prompt', { action: 'closed', kind: 'permission', id: 'per_1', sessionID: 'ses_1' });
  source.emit('prompt', frame);
  assert.equal(harness.spoken.length, 2);
});

test('session switch, stream error, takeover, and hidden page clear prompt state', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();
  const source = harness.eventSources[0];
  const frame = {
    action: 'open', kind: 'form', id: 'frm_1', sessionID: 'ses_1',
    title: 'Questions', fields: [{ title: 'Which?', custom: true }]
  };
  source.emit('prompt', frame);
  source.emit('session', { sessionID: 'ses_2' });
  assert.ok(harness.clearPromptCalls >= 1, 'session event did not clear prompt state');

  const beforeError = harness.clearPromptCalls;
  source.onerror();
  assert.ok(harness.clearPromptCalls > beforeError, 'stream error did not clear prompt state');

  const openedBefore = harness.promptFrames.length;
  source.emit('prompt', frame);
  assert.equal(harness.promptFrames.length, openedBefore + 1);
  vm.runInContext('window.RemoteDev.voiceTakeover()', harness.context);
  assert.ok(harness.clearPromptCalls >= 1);

  const openedAfterResume = harness.promptFrames.length;
  vm.runInContext('window.RemoteDev.voiceResume()', harness.context);
  await flush();
  const resumed = harness.eventSources[harness.eventSources.length - 1];
  resumed.emit('prompt', frame);
  assert.equal(harness.promptFrames.length, openedAfterResume + 1);
  harness.document.hidden = true;
  harness.document.dispatch('visibilitychange');
  assert.ok(harness.clearPromptCalls >= 1);
});

test('no browser speech APIs remain in the voice path or template', () => {
  assert.doesNotMatch(voiceSource, /SpeechRecognition|speechSynthesis|SpeechSynthesisUtterance/);
  assert.doesNotMatch(templateSource, /SpeechRecognition|speechSynthesis/);
  const clientIndex = templateSource.indexOf('/speech/client/v1/speech-client.js?v=');
  const voiceIndex = templateSource.indexOf('/static/voice.js');
  assert.ok(clientIndex !== -1, 'template must load the shared speech client with the asset version');
  assert.ok(voiceIndex > clientIndex, 'shared client must load before voice.js');
});
