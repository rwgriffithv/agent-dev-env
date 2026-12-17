'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '..', 'static', 'voice-text.js'), 'utf8');
const sandbox = { window: { RemoteDev: {} } };
vm.runInNewContext(source, sandbox);
const voiceText = sandbox.window.RemoteDev.voiceText;

function collect() {
  const spoken = [];
  return {
    spoken,
    stream: new voiceText.SpeechStream((sentence) => spoken.push(sentence))
  };
}

test('cleanSpeech strips markdown and preserves snake_case', () => {
  assert.equal(
    voiceText.cleanSpeech('Use **bold**, `code`, [label](https://example.com), my_file_name, and _italic_.'),
    'Use bold, code, label, my_file_name, and italic.'
  );
});

test('cleanSpeech leaves comparisons alone', () => {
  assert.equal(voiceText.cleanSpeech('If a < b > c then continue.'), 'If a < b > c then continue.');
});

test('SpeechStream emits sentences and skips fenced code', () => {
  const { spoken, stream } = collect();
  stream.delta(0, 'Intro\n```js\nconst x = 1;\n```\nDone.');
  stream.end();
  assert.deepEqual(spoken, ['Intro', 'Done.']);
});

test('SpeechStream handles four-backtick fences', () => {
  const { spoken, stream } = collect();
  stream.delta(0, 'Before\n````md\nconst y = 2;\n````\nAfter.');
  stream.end();
  assert.deepEqual(spoken, ['Before', 'After.']);
});

test('SpeechStream appends every delta of one text part', () => {
  const { spoken, stream } = collect();
  stream.delta(0, 'Hello');
  stream.delta(0, ' world');
  stream.delta(0, '. More text.');
  stream.end();
  assert.deepEqual(spoken, ['Hello world.', 'More text.']);
});

test('SpeechStream speaks a mid-message delta without waiting for part key 0', () => {
  const { spoken, stream } = collect();
  stream.delta(5, 'Resumed here. ');
  stream.delta(5, 'And more.');
  stream.end();
  assert.deepEqual(spoken, ['Resumed here.', 'And more.']);
});

test('SpeechStream flushes a partial part when the part key changes', () => {
  const { spoken, stream } = collect();
  stream.delta(0, 'First part without punctuation');
  stream.delta(1, 'Second part.');
  stream.end();
  assert.deepEqual(spoken, ['First part without punctuation', 'Second part.']);
});

test('SpeechStream resets an open fence when the part key changes', () => {
  const { spoken, stream } = collect();
  stream.delta(0, '```js\nconst x = 1;');
  stream.delta(1, 'Next part prose.');
  stream.end();
  assert.deepEqual(spoken, ['Next part prose.']);
});

test('SpeechStream accepts string keys and ignores missing or invalid keys', () => {
  const { spoken, stream } = collect();
  stream.delta('part-a', 'First part');
  stream.delta(undefined, ' still first');
  stream.delta(NaN, ' and first');
  stream.delta('part-b', 'Second part.');
  stream.end();
  assert.deepEqual(spoken, ['First part still first and first', 'Second part.']);
});

test('SpeechStream splits sentences across deltas', () => {
  const { spoken, stream } = collect();
  stream.delta(0, 'One. Two');
  stream.delta(0, ' three. Four.');
  stream.end();
  assert.deepEqual(spoken, ['One.', 'Two three.', 'Four.']);
});

test('SpeechStream speaks a final fragment without punctuation', () => {
  const { spoken, stream } = collect();
  stream.delta(0, 'No punctuation here');
  stream.end();
  assert.deepEqual(spoken, ['No punctuation here']);
});

test('SpeechStream speaks trailing prose after the last sentence', () => {
  const { spoken, stream } = collect();
  stream.delta(0, 'Done. Then a trailing fragment');
  stream.end();
  assert.deepEqual(spoken, ['Done.', 'Then a trailing fragment']);
});

test('SpeechStream drops an unterminated fence on end', () => {
  const { spoken, stream } = collect();
  stream.delta(0, 'Before\n```js\nconst x = 1;');
  stream.end();
  assert.deepEqual(spoken, ['Before']);
});

test('chunkSpeech bounds each utterance', () => {
  const chunks = voiceText.chunkSpeech('a'.repeat(450), 200);
  assert.deepEqual(Array.from(chunks, (chunk) => chunk.length), [200, 200, 50]);
});
