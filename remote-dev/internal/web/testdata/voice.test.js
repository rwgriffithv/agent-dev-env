'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const voiceSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'voice.js'), 'utf8');
const voiceCoreSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'voice-core.js'), 'utf8');
const voiceTextSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'voice-text.js'), 'utf8');
const clientLogicSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'client-logic.js'), 'utf8');
const opencodeLogicSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'opencode-voice-logic.js'), 'utf8');
const opencodeVoiceSource = fs.readFileSync(path.join(__dirname, '..', 'static', 'opencode-voice.js'), 'utf8');
const genericSources = [
  ['voice-core.js', voiceCoreSource],
  ['voice-text.js', voiceTextSource]
];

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
  const created = [];
  const spoken = [];
  const dictations = [];
  const statuses = [];
  const storage = new Map();
  if (options.savedPreference !== undefined) {
    storage.set('rd-voice', options.savedPreference);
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

  const body = {
    classList: { contains: (name) => name === 'terminal-body' },
    dataset: { csrf: options.csrf === undefined ? 'csrf-token' : options.csrf }
  };

  const document = {
    hidden: options.hidden === true,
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

  let source = null;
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
    SpeechClient: {
      version: '1',
      createSpeechController(config) {
        return new FakeController(config);
      }
    },
    RemoteDev: {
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
  vm.runInContext(voiceTextSource, context);

  source = {
    startCount: 0,
    stopCount: 0,
    voiceStartedCount: 0,
    visibilityCount: 0,
    hosts: [],
    start(host) {
      this.startCount += 1;
      this.host = host;
      this.hosts.push(host);
      if (options.onSourceStart) {
        options.onSourceStart(host);
      }
    },
    stop() {
      this.stopCount += 1;
    },
    onVoiceStarted() {
      this.voiceStartedCount += 1;
    },
    onVisibilityVisible() {
      this.visibilityCount += 1;
    }
  };

  const core = windowObject.RemoteDev.voiceCore = (function () {
    const holder = { window: windowObject, document, navigator: sandbox.navigator, console: sandbox.console };
    const coreContext = vm.createContext(holder);
    vm.runInContext(voiceCoreSource, coreContext);
    return holder.window.RemoteDev.voiceCore;
  })();
  const instance = core.create({
    speechClient: windowObject.SpeechClient,
    voiceText: windowObject.RemoteDev.voiceText,
    source,
    dictate(transcript, lang) {
      dictations.push({ transcript, lang });
    },
    showStatus(message, isError) {
      statuses.push({ message, isError: !!isError });
    }
  });
  assert.ok(instance, 'generic core did not initialize');
  windowObject.RemoteDev.voiceTakeover = instance.takeover;
  windowObject.RemoteDev.voiceResume = instance.resume;

  return {
    context,
    toggle,
    document,
    source,
    created,
    spoken,
    dictations,
    statuses,
    storage,
    get controller() {
      return created[0];
    },
    get host() {
      return source.host;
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
  assert.equal(harness.source.startCount, 1);
  assert.equal(harness.source.voiceStartedCount, 1);
  assert.equal(harness.host.ttsAvailable(), true);

  config.stt.onFinal('raw transcript');
  assert.deepEqual(harness.dictations, [{ transcript: 'raw transcript', lang: 'en-US' }]);
});

test('voice.js composes a final transcript through prompt dismissal and the terminal facade', async () => {
  const eventSources = [];
  const executed = [];
  const statuses = [];
  const paneChange = [];
  const paneReset = [];
  let escapes = 0;
  let createdController = null;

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
      for (const listener of this.listeners[type] || []) {
        listener({ data: JSON.stringify(payload) });
      }
    }
    close() {
      this.closed = true;
    }
  }

  const toggle = {
    hidden: true,
    title: '',
    listeners: Object.create(null),
    setAttribute() {},
    addEventListener(type, listener) {
      (this.listeners[type] || (this.listeners[type] = [])).push(listener);
    },
    click() {
      for (const listener of this.listeners.click || []) {
        listener();
      }
    }
  };
  const document = {
    hidden: false,
    body: {
      classList: { contains: (name) => name === 'terminal-body' },
      dataset: { csrf: 'csrf' }
    },
    getElementById(id) {
      return id === 'voice-toggle' ? toggle : null;
    },
    addEventListener() {}
  };
  const windowObject = {
    localStorage: { getItem() { return null; }, setItem() {} },
    location: { search: '', hash: '' },
    EventSource: FakeEventSource,
    setTimeout,
    clearTimeout,
    fetch() {
      return Promise.resolve({
        ok: true,
        json: () => Promise.resolve({ skills: ['design-change'] })
      });
    },
    SpeechClient: {
      version: '1',
      createSpeechController(config) {
        createdController = {
          config,
          start() {
            return Promise.resolve(defaultStatus());
          },
          speak() {
            return Promise.resolve();
          },
          stop() {}
        };
        return createdController;
      }
    },
    RemoteDev: {
      term: { focus() {} },
      terminalEffects: {
        executeDictation(transcript, lang, transform) {
          executed.push(windowObject.RemoteDev.logic.dictationAction(
            transcript, '', false, 8000, lang, transform));
        },
        sendEscape() {
          escapes += 1;
          return true;
        },
        showStatus(message, isError) {
          statuses.push({ message, isError: !!isError });
        },
        getInputContext() {
          return { bufferOn: false, alternate: true };
        },
        onPaneChange(listener) {
          paneChange.push(listener);
        },
        onPaneReset(listener) {
          paneReset.push(listener);
        }
      }
    }
  };
  const context = vm.createContext({
    window: windowObject,
    document,
    navigator: { language: 'en-US' },
    console: { debug() {} }
  });
  for (const source of [
    clientLogicSource,
    opencodeLogicSource,
    voiceTextSource,
    voiceCoreSource,
    opencodeVoiceSource,
    voiceSource
  ]) {
    vm.runInContext(source, context);
  }

  assert.equal(toggle.hidden, false);
  assert.equal(typeof windowObject.RemoteDev.voiceTakeover, 'function');
  toggle.click();
  await flush();
  assert.equal(eventSources.length, 1);
  assert.equal(eventSources[0].url, '/api/voice/stream');

  paneChange[0](true);
  await flush();
  const source = eventSources[0];
  source.emit('prompt', {
    action: 'open', kind: 'form', id: 'frm_1', sessionID: 'ses_1',
    title: 'Questions', fields: [{ title: 'Which?', custom: true }]
  });
  const controller = createdController;
  assert.ok(controller && controller.config.stt.onFinal);
  controller.config.stt.onFinal('design change skill');
  assert.equal(escapes, 1);
  assert.equal(executed.length, 0);

  source.emit('prompt', {
    action: 'closed', kind: 'form', id: 'frm_1', sessionID: 'ses_1'
  });
  assert.equal(executed.length, 1);
  assert.equal(executed[0].action, 'emit');
  assert.equal(executed[0].text, 'design-change skill ');
  assert.ok(Array.isArray(statuses));
});

test('missing modules leave the Voice control hidden without throwing', () => {
  const windowObject = { RemoteDev: { voiceText: {}, logic: {} } };
  const sandbox = { window: windowObject };
  const context = vm.createContext(sandbox);
  assert.doesNotThrow(() => vm.runInContext(voiceSource, context));
  assert.equal(windowObject.RemoteDev.voiceTakeover, undefined);
  assert.equal(windowObject.RemoteDev.voiceResume, undefined);
});

test('unsupported Opus disables all speech with a notice and does not start the source', async () => {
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
  assert.equal(harness.source.startCount, 0);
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
  assert.equal(harness.source.startCount, 0);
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
  assert.equal(harness.source.startCount, 0);
});

test('speech queue speaks text sequentially through the controller', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();

  harness.host.speak('First sentence.');
  harness.host.speak('Second sentence.');
  const controller = harness.controller;
  assert.deepEqual(harness.spoken, ['First sentence.']);
  controller.speaks[0].deferred.resolve();
  await flush();
  assert.deepEqual(harness.spoken, ['First sentence.', 'Second sentence.']);
  controller.speaks[1].deferred.resolve();
  await flush();
  assert.equal(harness.spoken.length, 2);
});

test('speech queue chunks long text and caps the backlog', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();
  const controller = harness.controller;

  harness.host.speak('a'.repeat(450));
  assert.deepEqual(Array.from(controller.speaks, (entry) => entry.text.length), [200]);
  controller.speaks[0].deferred.resolve();
  await flush();
  assert.deepEqual(controller.speaks.map((entry) => entry.text.length), [200, 200]);
  controller.speaks[1].deferred.resolve();
  await flush();
  assert.deepEqual(controller.speaks.map((entry) => entry.text.length), [200, 200, 50]);
  controller.speaks[2].deferred.resolve();
  await flush();

  // A runaway stream fills the bounded queue; newer utterances are dropped.
  harness.host.speak('x'.repeat(200 * 200));
  let resolved = 0;
  while (controller.speaks.length > resolved) {
    controller.speaks[resolved].deferred.resolve();
    resolved += 1;
    await flush();
  }
  assert.ok(resolved < 200, 'speech backlog was not bounded');
});

test('phrase interrupt drops the remaining spoken queue', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();

  harness.host.speak('First sentence.');
  harness.host.speak('Second sentence.');

  const controller = harness.controller;
  assert.deepEqual(harness.spoken, ['First sentence.']);
  controller.config.interrupt.onPhrase({ profile: 'interrupt', id: 'stop', phrase: 'stop' });
  controller.speaks[0].deferred.reject({ code: 'interrupted' });
  await flush();

  assert.deepEqual(harness.spoken, ['First sentence.']);
  assert.ok(harness.statuses.some((entry) => entry.message === 'Reading stopped.'));
});

test('a non-interrupt speak failure reports once and drops the rest of the queue', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();

  harness.host.speak('First sentence.');
  harness.host.speak('Second sentence.');
  const controller = harness.controller;
  controller.speaks[0].deferred.reject({ code: 'tts_unavailable' });
  await flush();

  assert.ok(harness.statuses.some((entry) =>
    entry.isError && entry.message === 'Reading replies failed.'));
  assert.equal(controller.speaks.length, 1);
});

test('takeover stops speech and source, and resume restarts both', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();
  const controller = harness.controller;
  assert.equal(controller.startCount, 1);
  assert.equal(harness.source.startCount, 1);

  vm.runInContext('window.RemoteDev.voiceTakeover()', harness.context);
  assert.equal(controller.stopCount, 1);
  assert.equal(harness.source.stopCount, 1);
  assert.equal(harness.toggle.attrs['aria-pressed'], 'true');
  assert.equal(harness.toggle.title, 'Voice paused: another device took over');

  vm.runInContext('window.RemoteDev.voiceResume()', harness.context);
  await flush();
  assert.equal(controller.startCount, 2);
  assert.equal(harness.source.startCount, 2);
});

test('hiding the page stops speech and source; showing restarts and notifies the source', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();
  const controller = harness.controller;
  assert.equal(controller.startCount, 1);

  harness.document.hidden = true;
  harness.document.dispatch('visibilitychange');
  assert.equal(controller.stopCount, 1);
  assert.equal(harness.source.stopCount, 1);

  harness.document.hidden = false;
  harness.document.dispatch('visibilitychange');
  await flush();
  assert.equal(controller.startCount, 2);
  assert.equal(harness.source.startCount, 2);
  assert.equal(harness.source.visibilityCount, 1);
});

test('visibility return notifies the source even while Voice is disabled', async () => {
  const harness = createHarness();
  assert.equal(harness.source.visibilityCount, 0);
  harness.document.hidden = true;
  harness.document.dispatch('visibilitychange');
  harness.document.hidden = false;
  harness.document.dispatch('visibilitychange');
  assert.equal(harness.source.visibilityCount, 1);
  assert.equal(harness.source.startCount, 0);
});

test('saved preference starts speech on load, including in a hidden tab', async () => {
  const harness = createHarness({ savedPreference: '1' });
  await flush();
  assert.equal(harness.created.length, 1);
  assert.equal(harness.controller.startCount, 1);
  assert.equal(harness.toggle.attrs['aria-pressed'], 'true');

  const hiddenHarness = createHarness({ savedPreference: '1', hidden: true });
  await flush();
  assert.equal(hiddenHarness.controller.startCount, 1);
  assert.equal(hiddenHarness.source.startCount, 1);
});

test('a stale start resolution does not start speech or the source after disable', async () => {
  const pending = createDeferred();
  const harness = createHarness({
    start() {
      return pending.promise;
    }
  });
  harness.toggle.click();
  harness.toggle.click();
  pending.resolve(defaultStatus());
  await flush();

  assert.equal(harness.toggle.attrs['aria-pressed'], 'false');
  assert.equal(harness.source.startCount, 0);
});

test('dictation-only voice starts the source without attempting synthesis', async () => {
  const harness = createHarness({
    start() {
      return Promise.resolve(defaultStatus({ tts: false }));
    }
  });
  harness.toggle.click();
  await flush();

  assert.equal(harness.source.startCount, 1);
  assert.equal(harness.host.ttsAvailable(), false);
  harness.host.speak('Should not be spoken.');
  assert.equal(harness.controller.speaks.length, 0);
});

test('source status callbacks render waiting and source notices without OpenCode knowledge', async () => {
  const harness = createHarness();
  harness.toggle.click();
  await flush();

  harness.host.setSourceStatus({ state: 'waiting', noteText: 'Voice on; waiting for the source' });
  assert.equal(harness.toggle.title, 'Voice on; waiting for the source');
  harness.host.setSourceStatus({ state: 'waiting', noteText: '' });
  assert.equal(harness.toggle.title, 'Voice on; waiting for the voice source');
  harness.host.setSourceStatus({ state: 'notice', noteText: 'Source unavailable in this browser.' });
  assert.equal(harness.toggle.title, 'Source unavailable in this browser.');

  const ttsOff = createHarness({
    start() {
      return Promise.resolve(defaultStatus({ tts: false }));
    }
  });
  ttsOff.toggle.click();
  await flush();
  ttsOff.host.setSourceStatus({ state: 'waiting', noteText: 'Voice on; waiting for the source' });
  assert.equal(ttsOff.toggle.title, 'Voice on: dictating; reading replies is unavailable');
});

test('no browser speech APIs or OpenCode terms remain in the generic voice runtime', () => {
  assert.doesNotMatch(voiceSource, /SpeechRecognition|speechSynthesis|SpeechSynthesisUtterance/);
  for (const [name, source] of genericSources) {
    assert.doesNotMatch(source, /SpeechRecognition|speechSynthesis|SpeechSynthesisUtterance/, name);
    assert.doesNotMatch(source, /OpenCode|opencode|\/api\/voice\/stream|\/api\/skills/, name);
  }
});
