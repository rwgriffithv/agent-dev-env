'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '..', 'static', 'client-logic.js'), 'utf8');
const sandbox = { window: {} };
vm.runInNewContext(source, sandbox);
const logic = sandbox.window.RemoteDev.logic;

// Values cross the vm realm boundary, so compare own fields in this realm.
function shape(value) {
  return { ...value };
}

test('reduceFullBuffer appends printable text', () => {
  assert.deepEqual(shape(logic.reduceFullBuffer('', 'hello', 256)), {
    value: 'hello',
    action: 'none'
  });
});

test('reduceFullBuffer backspaces one code point, including a surrogate pair', () => {
  assert.deepEqual(shape(logic.reduceFullBuffer('ab', '\u007fc', 256)), {
    value: 'ac',
    action: 'none'
  });
  assert.deepEqual(shape(logic.reduceFullBuffer('a\u{1F600}', '\u007f', 256)), {
    value: 'a',
    action: 'none'
  });
});

test('reduceFullBuffer sends the box plus newline on Enter', () => {
  assert.deepEqual(shape(logic.reduceFullBuffer('hello', '\r', 256)), {
    value: '',
    action: 'send-exit',
    payload: 'hello\r'
  });
  assert.deepEqual(shape(logic.reduceFullBuffer('', '\r', 256)), {
    value: '',
    action: 'send-exit',
    payload: '\r'
  });
});

test('reduceFullBuffer flushes the box before a control sequence', () => {
  assert.deepEqual(shape(logic.reduceFullBuffer('hello', '\u0003', 256)), {
    value: '',
    action: 'send-then-action',
    payload: 'hello',
    actionPayload: '\u0003'
  });
  assert.deepEqual(shape(logic.reduceFullBuffer('', '\u001b[A', 256)), {
    value: '',
    action: 'action',
    payload: '\u001b[A'
  });
});

test('reduceFullBuffer sends the whole box at the size cap', () => {
  assert.deepEqual(shape(logic.reduceFullBuffer('abc', 'de', 5)), {
    value: '',
    action: 'send',
    payload: 'abcde'
  });
});

test('closeOutcome keeps replacement and reset actions distinct', () => {
  assert.equal(logic.closeOutcome(4001, 0, 3).reconnectLabel, 'Take over');
  assert.equal(logic.closeOutcome(4000, 0, 3).showReset, true);
  assert.equal(logic.closeOutcome(4002, 0, 3).showReconnect, false);
  assert.equal(logic.closeOutcome(4002, 0, 3).showReset, true);
  assert.equal(logic.closeOutcome(4003, 0, 3).schedule, true);
  assert.equal(logic.closeOutcome(4004, 0, 3).login, true);
  assert.equal(logic.closeOutcome(4005, 0, 3).showReset, true);
});

test('closeOutcome probes only after repeated handshake failures', () => {
  const early = logic.closeOutcome(1006, 1, 3);
  assert.equal(early.attempt, 2);
  assert.equal(early.probe, false);
  assert.equal(early.schedule, true);

  const exhausted = logic.closeOutcome(1006, 3, 3);
  assert.equal(exhausted.attempt, 4);
  assert.equal(exhausted.probe, true);
  assert.equal(exhausted.schedule, false);

  const normal = logic.closeOutcome(1000, 0, 3);
  assert.equal(normal.attempt, 1);
  assert.equal(normal.schedule, true);
});

test('utteranceTimeout is a generous stall budget, not a duration estimate', () => {
  // A twelve-word sentence must not be cancelled at the old ~5.9 s mark.
  assert.equal(logic.utteranceTimeout('a'.repeat(65), 250, 15000, 120000), 16250);
  assert.equal(logic.utteranceTimeout('short', 250, 15000, 120000), 15000);
  assert.equal(logic.utteranceTimeout('a'.repeat(10000), 250, 15000, 120000), 120000);
});

test('trimLastCodePoint removes a whole surrogate pair', () => {
  assert.equal(logic.trimLastCodePoint('a\u{1F600}'), 'a');
  assert.equal(logic.trimLastCodePoint('ab'), 'a');
});

test('speechResumeOffset resumes after the spoken word', () => {
  const text = 'one two three four';
  assert.equal(logic.speechResumeOffset(text, 0, 3), 3);
  assert.equal(logic.speechResumeOffset(text, 4, 3), 7);
  assert.equal(logic.speechResumeOffset(text, 100, 5), text.length);
  assert.equal(logic.speechResumeOffset(text, -1, 2), 0);
  assert.equal(logic.speechResumeOffset(text, NaN, 2), 0);
  // A missing charLength leaves the offset at the word start instead of
  // skipping the word that was being spoken.
  assert.equal(logic.speechResumeOffset(text, 4, undefined), 4);
});

test('isSpeechInterruption treats engine cancellation as replayable', () => {
  for (const error of ['interrupted', 'canceled', 'audio-busy', 'synthesis-failed']) {
    assert.equal(logic.isSpeechInterruption(error), true, error);
  }
  assert.equal(logic.isSpeechInterruption('not-allowed'), false);
  assert.equal(logic.isSpeechInterruption(''), false);
  assert.equal(logic.isSpeechInterruption(undefined), false);
});

test('chooseVoice prefers a local voice for the page language', () => {
  const voices = [
    { name: 'remote en', lang: 'en-US', localService: false },
    { name: 'local en', lang: 'en-GB', localService: true },
    { name: 'local de', lang: 'de-DE', localService: true }
  ];
  assert.equal(logic.chooseVoice(voices, 'en-US').name, 'local en');
});

test('chooseVoice falls back to the first language match then null', () => {
  const voices = [
    { name: 'remote de', lang: 'de-DE', localService: false },
    { name: 'remote en', lang: 'en-US', localService: false }
  ];
  assert.equal(logic.chooseVoice(voices, 'en-US').name, 'remote en');
  assert.equal(logic.chooseVoice(voices, 'fr-FR'), null);
  assert.equal(logic.chooseVoice([], 'en-US'), null);
  assert.equal(logic.chooseVoice(null, 'en-US'), null);
});
