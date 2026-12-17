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

test('sanitizeTranscript neutralizes controls and strips ANSI sequences', () => {
  assert.equal(logic.sanitizeTranscript('\r\n\t'), '');
  assert.equal(logic.sanitizeTranscript('hello\r\nworld'), 'hello world');
  assert.equal(logic.sanitizeTranscript('\u001b[31mred\u001b[0m'), 'red');
  assert.equal(logic.sanitizeTranscript('\u009b31mred\u009b0m'), 'red');
  assert.equal(logic.sanitizeTranscript('\u001b]0;title\u0007hello'), 'hello');
  assert.equal(logic.sanitizeTranscript('\u001b]10;rgb:e6e6/e6e6/e6e6\u001b\\hello'), 'hello');
  assert.equal(logic.sanitizeTranscript('\u001b[31'), '[31');
  assert.equal(logic.sanitizeTranscript('a\u0000b'), 'a b');
  assert.equal(logic.sanitizeTranscript('\u0003'), '');
  assert.equal(logic.sanitizeTranscript('你好 😀'), '你好 😀');
});

test('normalizeTranscriptCase lowercases only fully uppercase segments', () => {
  assert.equal(logic.normalizeTranscriptCase('HELLO WORLD'), 'hello world');
  assert.equal(logic.normalizeTranscriptCase('HELLO 123'), 'hello 123');
  assert.equal(logic.normalizeTranscriptCase('Hello WORLD'), 'Hello WORLD');
  assert.equal(logic.normalizeTranscriptCase('hello world'), 'hello world');
  assert.equal(logic.normalizeTranscriptCase('123 !?'), '123 !?');
  assert.equal(logic.normalizeTranscriptCase(''), '');
  assert.deepEqual(
    shape(logic.dictationAction('HELLO WORLD PERIOD', '', false, 8000, 'en-US')),
    { action: 'emit', text: 'hello world. ' }
  );
  assert.deepEqual(
    shape(logic.dictationAction('LIST FILES ENTER', '', false, 8000, 'en-US')),
    { action: 'submit', target: 'pty', text: 'list files' }
  );
  assert.deepEqual(
    shape(logic.dictationAction('HELLO WORLD', '', true, 8000, 'en-US')),
    { action: 'buffer', data: 'hello world ' }
  );
});

test('dictationAction sanitizes and routes empty, emitted, and buffered input', () => {
  assert.deepEqual(shape(logic.dictationAction('\u0003', '', false, 8000)), {
    action: 'none'
  });
  assert.deepEqual(shape(logic.dictationAction('hello', '', false, 8000)), {
    action: 'emit',
    text: 'hello '
  });
  assert.deepEqual(
    shape(logic.dictationAction('\u001b[31mred\u001b[0m', '', false, 8000)),
    { action: 'emit', text: 'red ' }
  );
  assert.deepEqual(
    shape(logic.dictationAction('\u001b]10;rgb:e6e6/e6e6/e6e6\u001b\\hello', '', true, 8000)),
    { action: 'buffer', data: 'hello ' }
  );
  assert.deepEqual(
    shape(logic.dictationAction('\u001b]10;rgb:e6e6/e6e6/e6e6\u001b\\', '', true, 8000)),
    { action: 'none' }
  );
  assert.deepEqual(shape(logic.dictationAction('world', 'Hello', true, 8000)), {
    action: 'buffer',
    data: ' world '
  });
  assert.deepEqual(shape(logic.dictationAction('Hello', '', true, 8000)), {
    action: 'buffer',
    data: 'Hello '
  });
  assert.deepEqual(shape(logic.dictationAction('world', 'Hello ', true, 8000)), {
    action: 'buffer',
    data: 'world '
  });
  assert.deepEqual(shape(logic.dictationAction('world', 'Hello\n', true, 8000)), {
    action: 'buffer',
    data: 'world '
  });
});

test('dictationAction ignores current and maxChars when Buffer is off', () => {
  assert.deepEqual(shape(logic.dictationAction('hello', 'x'.repeat(9000), false, 1)), {
    action: 'emit',
    text: 'hello '
  });
  assert.deepEqual(shape(logic.dictationAction('list files enter', 'x'.repeat(9000), false, 1)), {
    action: 'submit',
    target: 'pty',
    text: 'list files'
  });
});

test('the removed dictation helpers and actions are gone', () => {
  assert.equal(logic.dictationJoiner, undefined);
  const allowed = new Set(['none', 'clear', 'emit', 'buffer', 'submit', 'limit']);
  const cases = [
    ['', '', false, 8000],
    ['clear', 'Hello.', true, 8000],
    ['hello', '', false, 8000],
    ['hello', 'Hello.', true, 8000],
    ['list files enter', 'Hello.', true, 8000],
    ['period', 'Hello.', true, 8000],
    ['return', 'Hello.', false, 8000],
    ['x'.repeat(9000), 'x'.repeat(7999), true, 8000],
    ['hello', 'x'.repeat(7999), true, 8000]
  ];
  for (const [segment, current, fullBuffer, maxChars] of cases) {
    const decision = logic.dictationAction(segment, current, fullBuffer, maxChars, 'en-US');
    assert.ok(allowed.has(decision.action), decision.action);
    if (decision.action === 'submit') {
      assert.ok(decision.target === 'pty' || decision.target === 'buffer');
      assert.equal(decision.target === 'buffer', fullBuffer);
    }
    if (decision.action === 'limit') {
      assert.equal(fullBuffer, true);
    }
  }
});

test('dictationAction refuses a Buffer segment that would overflow the cap', () => {
  const cap = 20;
  // An empty buffer accepts the segment plus its trailing space.
  assert.deepEqual(shape(logic.dictationAction('hello', '', true, cap)), {
    action: 'buffer',
    data: 'hello '
  });
  // A non-whitespace boundary adds one leading space to the append.
  assert.deepEqual(shape(logic.dictationAction('hello', 'x'.repeat(14), true, cap)), {
    action: 'limit'
  });
  // Exactly fills the cap; one more code point would be refused.
  assert.deepEqual(shape(logic.dictationAction('hello', 'x'.repeat(13), true, cap)), {
    action: 'buffer',
    data: ' hello '
  });
  assert.deepEqual(shape(logic.dictationAction('\u{1F600}', 'x'.repeat(17), true, cap)), {
    action: 'buffer',
    data: ' \u{1F600} '
  });
  assert.deepEqual(shape(logic.dictationAction('\u{1F600}', 'x'.repeat(18), true, cap)), {
    action: 'limit'
  });
  // Submit text shares the same cap.
  assert.deepEqual(shape(logic.dictationAction('hello enter', 'x'.repeat(14), true, cap)), {
    action: 'submit',
    target: 'buffer',
    text: ' hello'
  });
  assert.deepEqual(shape(logic.dictationAction('hello enter', 'x'.repeat(15), true, cap)), {
    action: 'limit',
    submit: true
  });
  // A bare submit needs no room and always flushes.
  assert.deepEqual(shape(logic.dictationAction('enter', 'x'.repeat(20), true, cap)), {
    action: 'submit',
    target: 'buffer',
    text: ''
  });
});

test('Buffer-on decisions compose with bufferEdit at the same cap', () => {
  const cap = 20;
  const cases = [
    ['hello', ''],
    ['hello', 'x'.repeat(13)],
    ['\u{1F600}', 'x'.repeat(17)]
  ];
  for (const [transcript, current] of cases) {
    const decision = logic.dictationAction(transcript, current, true, cap);
    assert.equal(decision.action, 'buffer', transcript);
    const result = logic.bufferEdit(
      { text: current, cursor: current.length, kill: '' },
      decision.data,
      cap
    );
    assert.equal(result.action, 'none', transcript);
    assert.equal(result.text, current + decision.data);
    assert.ok(logic.bufferLength(result.text) <= cap);
  }
  assert.equal(
    logic.bufferLength('x'.repeat(13) + logic.dictationAction('hello', 'x'.repeat(13), true, cap).data),
    cap
  );
});

test('punctuateTranscript converts English terminal commands', () => {
  const cases = [
    ['I will be there at six period', 'I will be there at six.'],
    ['I will be there at six full stop', 'I will be there at six.'],
    ['I will be there at six comma', 'I will be there at six,'],
    ['Are you coming question mark', 'Are you coming?'],
    ['That is great exclamation point', 'That is great!'],
    ['That is great exclamation mark', 'That is great!'],
    ['Note this colon', 'Note this:'],
    ['One thing semicolon', 'One thing;'],
    ['period', '.'],
    ['Period.', '.'],
    ['comma', ','],
    ['question mark', '?'],
    ['exclamation point', '!'],
    ['colon', ':'],
    ['semicolon', ';'],
    ['full stop', '.'],
    ['Hello period.', 'Hello.'],
    ['Hello period,', 'Hello.'],
    ['Hello question mark?', 'Hello?'],
    ['Hello, period', 'Hello.'],
    ['Hello, comma', 'Hello,'],
    ['Hello. period', 'Hello.'],
    ['Hello? period', 'Hello?'],
    ['Hello! comma', 'Hello!'],
    ['Hello; period', 'Hello.'],
    ['Hello: comma', 'Hello,'],
    ['  Hello period  ', 'Hello.'],
    ['你好 😀 period', '你好 😀.']
  ];
  for (const [input, expected] of cases) {
    assert.equal(logic.punctuateTranscript(input, 'en-US'), expected, input);
  }
});

test('punctuateTranscript leaves ordinary prose and non-English text unchanged', () => {
  assert.equal(logic.punctuateTranscript('a period of time', 'en-US'), 'a period of time');
  assert.equal(logic.punctuateTranscript('the comma is optional', 'en-US'), 'the comma is optional');
  assert.equal(
    logic.punctuateTranscript('The question mark is missing', 'en-US'),
    'The question mark is missing'
  );
  assert.equal(logic.punctuateTranscript('dot dot dot', 'en-US'), 'dot dot dot');
  assert.equal(logic.punctuateTranscript('Hello period', 'EN-gb'), 'Hello.');
  assert.equal(logic.punctuateTranscript('Hello period', 'en'), 'Hello.');
  assert.equal(logic.punctuateTranscript('Hello period', 'de-DE'), 'Hello period');
  assert.equal(logic.punctuateTranscript('Hello period', 'fr-FR'), 'Hello period');
  assert.equal(logic.punctuateTranscript('Hello period', undefined), 'Hello period');
  assert.equal(logic.punctuateTranscript('', 'en-US'), '');
  assert.equal(logic.punctuateTranscript(null, 'en-US'), '');
  assert.equal(logic.punctuateTranscript('   ', 'en-US'), '');
  // Known limitation: a sentence-final noun is indistinguishable from a command.
  assert.equal(logic.punctuateTranscript('I studied the period', 'en-US'), 'I studied the.');
});

test('dictationAction applies spoken punctuation before spacing and routing', () => {
  assert.deepEqual(shape(logic.dictationAction('hello period', '', false, 8000, 'en-US')), {
    action: 'emit',
    text: 'hello. '
  });
  assert.deepEqual(shape(logic.dictationAction('period', '', false, 8000, 'en-US')), {
    action: 'emit',
    text: '. '
  });
  assert.deepEqual(shape(logic.dictationAction('\u0003', '', false, 8000, 'en-US')), {
    action: 'none'
  });
  assert.deepEqual(shape(logic.dictationAction('world comma', 'Hello', true, 8000, 'en-US')), {
    action: 'buffer',
    data: ' world, '
  });
  assert.deepEqual(shape(logic.dictationAction('world period', 'Hello.', true, 8000, 'en-US')), {
    action: 'buffer',
    data: ' world. '
  });
  assert.deepEqual(shape(logic.dictationAction('world period', 'Hello', true, 8000, 'de-DE')), {
    action: 'buffer',
    data: ' world period '
  });

  // A standalone spoken mark is ordinary text in the simple rule: it gets a
  // boundary space and a trailing space, even after existing text.
  assert.deepEqual(shape(logic.dictationAction('period', 'Hello', true, 8000, 'en-US')), {
    action: 'buffer',
    data: ' . '
  });
  assert.deepEqual(shape(logic.dictationAction('period', '', true, 8000, 'en-US')), {
    action: 'buffer',
    data: '. '
  });
  // Within one segment, existing sentence punctuation is still not doubled.
  assert.deepEqual(shape(logic.dictationAction('hello period', 'Hello.', true, 8000, 'en-US')), {
    action: 'buffer',
    data: ' hello. '
  });
});

test('bufferLength counts code points, not UTF-16 units', () => {
  assert.equal(logic.bufferLength(''), 0);
  assert.equal(logic.bufferLength('abc'), 3);
  assert.equal(logic.bufferLength('a\u{1F600}'), 2);
  assert.equal(logic.bufferLength('\uD800'), 1);
  assert.equal(logic.bufferLength('e\u0301'), 2);
  assert.equal(logic.bufferLength('👨‍👩‍👧'), 5);
});

test('pasteBuffer never splits a surrogate pair at the cap', () => {
  const empty = { text: '', cursor: 0, kill: '' };
  assert.equal(logic.pasteBuffer(empty, 'abcdef', 3).text, 'abc');
  assert.equal(logic.pasteBuffer(empty, 'abcdef', 6).text, 'abcdef');
  assert.equal(logic.pasteBuffer(empty, 'abcdef', 0).text, '');
  assert.equal(logic.pasteBuffer(empty, 'a\u{1F600}b', 2).text, 'a\u{1F600}');
  assert.equal(logic.pasteBuffer(empty, 'a\u{1F600}b', 1).text, 'a');
  assert.equal(logic.pasteBuffer(empty, '\uD800', 1).text, '\uD800');
});

test('bufferCountLabel reports the finite cap', () => {
  assert.equal(logic.bufferCountLabel(0, 8000), '0/8000');
  assert.equal(logic.bufferCountLabel(5, 8000), '5/8000');
  assert.equal(logic.bufferCountLabel(8000, 8000), '8000/8000');
  assert.equal(logic.bufferCountLabel(NaN, 8000), '0/8000');
});

test('the buffer cap stays within the WebSocket read limit it mirrors', () => {
  const app = fs.readFileSync(path.join(__dirname, '..', 'static', 'app.js'), 'utf8');
  const ws = fs.readFileSync(path.join(__dirname, '..', 'ws.go'), 'utf8');
  const capMatch = /var FULL_BUFFER_MAX_CHARS = (\d+);/.exec(app);
  const limitMatch = /wsReadLimit\s*=\s*(\d+)\s*\*\s*(\d+)/.exec(ws);
  assert.ok(capMatch, 'FULL_BUFFER_MAX_CHARS not found in app.js');
  assert.ok(limitMatch, 'wsReadLimit not found in ws.go');
  const cap = Number(capMatch[1]);
  const limit = Number(limitMatch[1]) * Number(limitMatch[2]);
  // Worst case is 4 UTF-8 bytes per code point; the Enter path adds one byte.
  assert.ok(
    cap * 4 + 1 <= limit,
    cap + ' code points can exceed the ' + limit + '-byte WebSocket limit'
  );
});

test('sendDictation dispatches every dictation action', () => {
  const app = fs.readFileSync(path.join(__dirname, '..', 'static', 'app.js'), 'utf8');
  const start = app.indexOf('function sendDictation');
  const end = app.indexOf('function updateFullBufferUi', start);
  assert.ok(start !== -1 && end > start, 'sendDictation not found in app.js');
  const body = app.slice(start, end);
  for (const action of ['clear', 'emit', 'buffer', 'submit', 'limit']) {
    assert.match(body, new RegExp("case '" + action + "':"), action + ' is not handled');
  }
});

test('sendDictation routes OpenCode prompts before normal dictation', () => {
  const app = fs.readFileSync(path.join(__dirname, '..', 'static', 'app.js'), 'utf8');
  const start = app.indexOf('function sendDictation');
  const end = app.indexOf('function updateFullBufferUi', start);
  assert.ok(start !== -1 && end > start, 'sendDictation not found in app.js');
  const body = app.slice(start, end);
  assert.match(body, /clientLogic\.promptRoute\(/);
  assert.ok(body.includes("promptPlan === 'hold-permission'"));
  assert.ok(body.includes("promptPlan === 'dismiss-form'"));
  assert.ok(body.includes(String.raw`sendPtyData('\u001b')`));
  assert.ok(app.includes('window.RemoteDev.applyVoicePrompt = applyVoicePrompt;'));
  assert.ok(app.includes('window.RemoteDev.clearVoicePrompt = clearVoicePrompt;'));
});

test('the clear macro empties the buffer from any caret position', () => {
  assert.deepEqual(shape(logic.bufferEdit(
    { text: 'hello world', cursor: 5, kill: 'old' }, '\u0001\u000b', 8000
  )), {
    text: '', cursor: 0, kill: 'hello world', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit(
    { text: '', cursor: 0, kill: 'old' }, '\u0001\u000b', 8000
  )), {
    text: '', cursor: 0, kill: 'old', action: 'none'
  });
});

test('the clear button and voice action share one clear input path', () => {
  const template = fs.readFileSync(path.join(__dirname, '..', 'templates', 'terminal.html'), 'utf8');
  const app = fs.readFileSync(path.join(__dirname, '..', 'static', 'app.js'), 'utf8');
  const mobile = fs.readFileSync(path.join(__dirname, '..', 'static', 'mobile.js'), 'utf8');
  const keybar = template.slice(template.indexOf('<nav id="keybar"'));
  const firstButton = /<button[^>]*>/.exec(keybar);
  assert.ok(firstButton, 'keybar has no buttons');
  assert.match(firstButton[0], /data-action="clear"/);
  assert.ok(keybar.indexOf('data-action="clear"') < keybar.indexOf('data-action="ctrl"'));
  assert.ok(keybar.indexOf('data-action="clear"') < keybar.indexOf('data-action="alt"'));
  assert.ok(mobile.includes("if (action === 'clear')"));
  assert.ok(mobile.includes('RemoteDev.clearInput();'));
  assert.ok(app.includes("var CLEAR_LINE_MACRO = '\\u0001\\u000b';"));
  assert.ok(app.includes('function clearInput() {\n    sendInput(CLEAR_LINE_MACRO);\n  }'));
  assert.ok(app.includes("case 'clear':\n        clearInput();"));
  assert.ok(app.includes('window.RemoteDev.clearInput = clearInput;'));
});

test('the keybar omits tmux and Voice stays in the top-left cluster', () => {
  const template = fs.readFileSync(path.join(__dirname, '..', 'templates', 'terminal.html'), 'utf8');
  const app = fs.readFileSync(path.join(__dirname, '..', 'static', 'app.js'), 'utf8');
  const mobile = fs.readFileSync(path.join(__dirname, '..', 'static', 'mobile.js'), 'utf8');
  const keybarStart = template.indexOf('<nav id="keybar"');
  const keybarEnd = template.indexOf('</nav>', keybarStart);
  assert.ok(keybarStart !== -1 && keybarEnd > keybarStart, 'keybar not found');
  const keybar = template.slice(keybarStart, keybarEnd);
  assert.ok(!keybar.includes('data-key="tmux"'), 'keybar still has a tmux button');
  assert.ok(!/>\s*tmux\s*</i.test(keybar), 'keybar still has a tmux label');
  assert.ok(!mobile.includes("'tmux':"), 'mobile.js still maps a tmux key');
  const topbarStart = template.indexOf('<div class="topbar-start">');
  const brand = template.indexOf('<div class="brand"');
  const voice = template.indexOf('id="voice-toggle"');
  const actions = template.indexOf('<div class="topbar-actions">');
  assert.ok(
    topbarStart !== -1 && brand > topbarStart && voice > brand && voice < actions,
    'Voice must follow the brand/status group in the top-left cluster before the action row'
  );
  const actionsHtml = template.slice(actions, template.indexOf('</header>', actions));
  assert.ok(!actionsHtml.includes('id="voice-toggle"'), 'Voice is still in the action row');
  assert.ok(app.includes('window.RemoteDev.refitTerminal = fitIfDimensionsChanged;'));
  assert.ok(mobile.includes('RemoteDev.refitTerminal()'));
});

test('bufferEdit appends printable text and enforces the cap', () => {
  assert.deepEqual(shape(logic.bufferEdit({ text: '', cursor: 0, kill: '' }, 'hello', 8000)), {
    text: 'hello', cursor: 5, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 3, kill: '' }, 'de', 5)), {
    text: 'abcde', cursor: 5, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 3, kill: '' }, 'def', 5)), {
    text: 'abcde', cursor: 5, kill: '', action: 'limit'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: '', cursor: 0, kill: '' }, 'a\u{1F600}b', 1)), {
    text: 'a', cursor: 1, kill: '', action: 'limit'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'a', cursor: 1, kill: '' }, '\u{1F600}', 2)), {
    text: 'a\u{1F600}', cursor: 3, kill: '', action: 'none'
  });
});

test('bufferEdit caps backspace replacement and non-positive caps', () => {
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 3, kill: '' }, '\u007fde', 3)), {
    text: 'abd', cursor: 3, kill: '', action: 'limit'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 3, kill: '' }, '\u007fde', 4)), {
    text: 'abde', cursor: 4, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 3, kill: '' }, 'd', 0)), {
    text: 'abc', cursor: 3, kill: '', action: 'limit'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 3, kill: '' }, 'd', -1)), {
    text: 'abc', cursor: 3, kill: '', action: 'limit'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 3, kill: '' }, '\r', 0)), {
    text: '', cursor: 0, kill: '', action: 'send-stay', payload: 'abc\r'
  });
});

test('bufferSubmitFrames separates text from the Enter key', () => {
  assert.deepEqual(shape(logic.bufferSubmitFrames('hello\r')), {
    text: 'hello',
    enter: true
  });
  assert.deepEqual(shape(logic.bufferSubmitFrames('\r')), {
    text: '',
    enter: true
  });
  assert.deepEqual(shape(logic.bufferSubmitFrames('hello')), {
    text: 'hello',
    enter: false
  });
  assert.deepEqual(shape(logic.bufferSubmitFrames('')), {
    text: '',
    enter: false
  });
  assert.deepEqual(shape(logic.bufferSubmitFrames(null)), {
    text: '',
    enter: false
  });
});

test('bufferEdit never transmits the buffer on control input', () => {
  const state = { text: 'hello', cursor: 5, kill: '' };
  for (const data of ['\u0003', '\u0009', '\u001b', '\u001b[A', '\u001b[Z']) {
    assert.deepEqual(shape(logic.bufferEdit(state, data, 8000)), {
      text: 'hello',
      cursor: 5,
      kill: '',
      action: 'none'
    }, JSON.stringify(data));
  }
});

test('bufferEdit moves the caret with Readline controls and arrows', () => {
  const start = { text: 'abc', cursor: 3, kill: '' };
  assert.deepEqual(shape(logic.bufferEdit(start, '\u0001', 8000)), {
    text: 'abc', cursor: 0, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit(start, '\u0002', 8000)), {
    text: 'abc', cursor: 2, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 0, kill: '' }, '\u0006', 8000)), {
    text: 'abc', cursor: 1, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit(start, '\u0005', 8000)), {
    text: 'abc', cursor: 3, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit(start, '\u001b[D', 8000)), {
    text: 'abc', cursor: 2, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 0, kill: '' }, '\u001b[C', 8000)), {
    text: 'abc', cursor: 1, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit(start, '\u001b[H', 8000)), {
    text: 'abc', cursor: 0, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 0, kill: '' }, '\u001b[F', 8000)), {
    text: 'abc', cursor: 3, kill: '', action: 'none'
  });
});

test('bufferEdit treats surrogate pairs as one caret step', () => {
  const text = 'a\u{1F600}b';
  const between = logic.bufferEdit({ text: text, cursor: 2, kill: '' }, '\u0006', 8000);
  assert.equal(between.cursor, 3);
  const left = logic.bufferEdit({ text: text, cursor: 3, kill: '' }, '\u0002', 8000);
  assert.equal(left.cursor, 1);
  const right = logic.bufferEdit({ text: text, cursor: 1, kill: '' }, '\u0006', 8000);
  assert.equal(right.cursor, 3);
});

test('bufferEdit deletes at the caret, including a backward surrogate pair', () => {
  assert.deepEqual(shape(logic.bufferEdit({ text: 'a\u{1F600}b', cursor: 1, kill: '' }, '\u0004', 8000)), {
    text: 'ab', cursor: 1, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'a\u{1F600}b', cursor: 3, kill: '' }, '\u007f', 8000)), {
    text: 'ab', cursor: 1, kill: '', action: 'none'
  });
  assert.deepEqual(shape(logic.bufferEdit({ text: 'abc', cursor: 3, kill: '' }, '\u0004', 8000)), {
    text: 'abc', cursor: 3, kill: '', action: 'none'
  });
});

test('bufferEdit cuts to end, start, and the previous word, then yanks', () => {
  let result = logic.bufferEdit({ text: 'hello world', cursor: 5, kill: '' }, '\u000b', 8000);
  assert.deepEqual(shape(result), {
    text: 'hello', cursor: 5, kill: ' world', action: 'none'
  });

  result = logic.bufferEdit(result, '\u0001', 8000);
  result = logic.bufferEdit(result, '\u0019', 8000);
  assert.deepEqual(shape(result), {
    text: ' worldhello', cursor: 6, kill: ' world', action: 'none'
  });

  assert.deepEqual(shape(logic.bufferEdit({ text: 'hello world', cursor: 5, kill: '' }, '\u0015', 8000)), {
    text: ' world', cursor: 0, kill: 'hello', action: 'none'
  });

  let words = logic.bufferEdit({ text: 'hello brave world', cursor: 17, kill: '' }, '\u0017', 8000);
  assert.deepEqual(shape(words), {
    text: 'hello brave ', cursor: 12, kill: 'world', action: 'none'
  });
  words = logic.bufferEdit(words, '\u0017', 8000);
  assert.deepEqual(shape(words), {
    text: 'hello ', cursor: 6, kill: 'brave ', action: 'none'
  });
});

test('bufferEdit leaves the kill buffer alone when a cut is empty', () => {
  const result = logic.bufferEdit({ text: 'abc', cursor: 3, kill: 'old' }, '\u000b', 8000);
  assert.equal(result.kill, 'old');
  assert.equal(result.text, 'abc');
});

test('bufferEdit sends the whole buffer on Enter, not just the visible tail', () => {
  assert.deepEqual(shape(logic.bufferEdit({ text: 'hello', cursor: 2, kill: 'x' }, '\r', 8000)), {
    text: '', cursor: 0, kill: 'x', action: 'send-stay', payload: 'hello\r'
  });
});

test('bufferEdit swallows an unknown escape sequence instead of inserting it', () => {
  assert.deepEqual(shape(logic.bufferEdit({ text: '', cursor: 0, kill: '' }, '\u001b[99~x', 8000)), {
    text: 'x', cursor: 1, kill: '', action: 'none'
  });
});

test('isTerminalReply recognizes complete string-control replies', () => {
  const fg = '\u001b]10;rgb:e6e6/e6e6/e6e6\u001b\\';
  const bg = '\u001b]11;rgb:1111/1414/1717\u001b\\';
  assert.equal(logic.isTerminalReply(fg), true);
  assert.equal(logic.isTerminalReply(fg + bg), true);
  assert.equal(logic.isTerminalReply('\u001b]10;rgb:e6e6/e6e6/e6e6\u0007'), true);
  assert.equal(logic.isTerminalReply('\u009d10;rgb:e6e6/e6e6/e6e6\u009c'), true);
  assert.equal(logic.isTerminalReply('\u001bP1;2|payload\u001b\\'), true);
  assert.equal(logic.isTerminalReply('\u001b]10;rgb:e6e6/e6e6/e6e6'), false);
  assert.equal(logic.isTerminalReply('\u001b[I'), false);
  assert.equal(logic.isTerminalReply('typed'), false);
  assert.equal(logic.isTerminalReply(''), false);
});

test('bufferEdit swallows OSC and DCS replies instead of inserting their payload', () => {
  const state = { text: 'keep', cursor: 4, kill: 'old' };
  for (const data of [
    '\u001b]10;rgb:e6e6/e6e6/e6e6\u001b\\',
    '\u001b]11;rgb:1111/1414/1717\u0007',
    '\u001bP1;2|payload\u001b\\',
    '\u009d10;rgb:e6e6/e6e6/e6e6\u009c',
    '\u001b]10;rgb:e6e6/e6e6/e6e6',
    '\u001bP1;2|payload'
  ]) {
    assert.deepEqual(shape(logic.bufferEdit(state, data, 8000)), {
      text: 'keep', cursor: 4, kill: 'old', action: 'none'
    }, JSON.stringify(data));
  }
  assert.deepEqual(shape(logic.bufferEdit({ text: '', cursor: 0, kill: '' },
    '\u001b]10;rgb:e6e6/e6e6/e6e6\u001b\\x', 8000)), {
    text: 'x', cursor: 1, kill: '', action: 'none'
  });
});

test('pasteBuffer normalizes line breaks and controls, then inserts at the caret', () => {
  const empty = { text: '', cursor: 0, kill: '' };
  assert.equal(logic.pasteBuffer(empty, 'a\r\nb\rc\nd', 8000).text, 'a b c d');
  assert.equal(logic.pasteBuffer(empty, null, 8000).text, '');
  assert.equal(
    logic.pasteBuffer(empty, 'a\u001b[Ab\u0003c\u0000d\u0009e\u0085f', 8000).text,
    'a [Ab c d e f'
  );
  assert.deepEqual(shape(logic.pasteBuffer(
    { text: 'hello world', cursor: 6, kill: 'x' },
    'a\r\nb\rc\nd',
    8000
  )), {
    text: 'hello a b c dworld',
    cursor: 13,
    kill: 'x',
    action: 'none'
  });
  const pasted = logic.pasteBuffer(
    { text: '', cursor: 0, kill: '' },
    'echo\u0003done\r\nnext\u009b',
    8000
  );
  assert.equal(pasted.text, 'echo done next ');
  assert.ok(!/[\u0000-\u001f\u007f-\u009f]/.test(pasted.text));
});

test('pasteBuffer truncates at the cap without transmitting', () => {
  assert.deepEqual(shape(logic.pasteBuffer({ text: 'ab', cursor: 2, kill: '' }, 'cdef', 4)), {
    text: 'abcd', cursor: 4, kill: '', action: 'limit'
  });
  assert.deepEqual(shape(logic.pasteBuffer({ text: 'abcd', cursor: 4, kill: '' }, 'e', 4)), {
    text: 'abcd', cursor: 4, kill: '', action: 'limit'
  });
});

test('closeOutcome keeps replacement and reset actions distinct', () => {
  assert.equal(logic.closeOutcome(4001, 0, 3).reconnectLabel, 'Take over');
  assert.equal(logic.closeOutcome(4001, 0, 3).takeover, true);
  assert.equal(logic.closeOutcome(4000, 0, 3).takeover, false);
  assert.equal(logic.closeOutcome(4000, 0, 3).showReset, true);
  assert.equal(logic.closeOutcome(4002, 0, 3).showReconnect, false);
  assert.equal(logic.closeOutcome(4002, 0, 3).showReset, true);
  assert.equal(logic.closeOutcome(4003, 0, 3).schedule, true);
  assert.equal(logic.closeOutcome(4004, 0, 3).login, true);
  assert.equal(logic.closeOutcome(4005, 0, 3).showReset, true);
  assert.equal(logic.closeOutcome(4006, 0, 3).showReconnect, true);
  assert.equal(logic.closeOutcome(4006, 0, 3).schedule, false);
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

test('dictationAction clears only on a standalone clear segment', () => {
  for (const transcript of ['clear', 'CLEAR', 'Clear', ' clear ', 'clear.', 'CLEAR!']) {
    for (const fullBuffer of [false, true]) {
      assert.deepEqual(
        shape(logic.dictationAction(transcript, 'draft text', fullBuffer, 8, 'en-US')),
        { action: 'clear' },
        transcript + ' fullBuffer=' + fullBuffer
      );
    }
  }
  for (const transcript of [
    'clear the screen',
    'please clear',
    'clearance',
    'clear clear',
    'clear period'
  ]) {
    assert.notEqual(
      logic.dictationAction(transcript, '', false, 8000, 'en-US').action,
      'clear',
      transcript
    );
  }
  assert.deepEqual(shape(logic.dictationAction('clear enter', '', false, 8000, 'en-US')), {
    action: 'submit',
    target: 'pty',
    text: 'clear'
  });
  assert.deepEqual(shape(logic.dictationAction('clear send', 'draft', true, 8000, 'en-US')), {
    action: 'submit',
    target: 'buffer',
    text: ' clear'
  });
  assert.deepEqual(shape(logic.dictationAction('clear period', '', false, 8000, 'en-US')), {
    action: 'emit',
    text: 'clear. '
  });
});

test('dictationAction treats enter/send/submit as trailing submit commands', () => {
  const cases = [
    ['enter', ''],
    ['send', ''],
    ['submit', ''],
    ['Enter.', ''],
    ['Send!', ''],
    ['Send...', ''],
    ['SUBMIT', ''],
    ['Submit.', ''],
    ['list files enter', 'list files'],
    ['list files send', 'list files'],
    ['list files submit', 'list files'],
    ['run the tests, send', 'run the tests,'],
    ['enter enter', 'enter']
  ];
  for (const [transcript, text] of cases) {
    assert.deepEqual(shape(logic.dictationAction(transcript, '', false, 8000, 'en-US')), {
      action: 'submit',
      target: 'pty',
      text
    }, transcript);
  }
  // Not at the end: the word is ordinary prose.
  assert.deepEqual(shape(logic.dictationAction('please enter the value', '', false, 8000, 'en-US')), {
    action: 'emit',
    text: 'please enter the value '
  });
  // `return` is ordinary text, never a submit word.
  assert.deepEqual(shape(logic.dictationAction('return', '', false, 8000, 'en-US')), {
    action: 'emit',
    text: 'return '
  });
  assert.deepEqual(shape(logic.dictationAction('please return the book', '', true, 8000, 'en-US')), {
    action: 'buffer',
    data: 'please return the book '
  });
  // Buffer mode accepts a trailing command too and submits the whole box.
  assert.deepEqual(shape(logic.dictationAction('list files enter', 'hello', true, 8000, 'en-US')), {
    action: 'submit',
    target: 'buffer',
    text: ' list files'
  });
  assert.deepEqual(shape(logic.dictationAction('enter', 'hello', true, 8000, 'en-US')), {
    action: 'submit',
    target: 'buffer',
    text: ''
  });
  assert.deepEqual(shape(logic.dictationAction('submit', '', true, 8000, 'en-US')), {
    action: 'submit',
    target: 'buffer',
    text: ''
  });
  // Punctuation after the stripped command is still converted.
  assert.deepEqual(shape(logic.dictationAction('hello period send', '', false, 8000, 'en-US')), {
    action: 'submit',
    target: 'pty',
    text: 'hello.'
  });
  assert.deepEqual(shape(logic.dictationAction('hello period send', '', true, 8000, 'en-US')), {
    action: 'submit',
    target: 'buffer',
    text: 'hello.'
  });
});

test('scrollMode prefers alternate, then mouse, then shell', () => {
  assert.equal(logic.scrollMode(true, true, true), 'tui');
  assert.equal(logic.scrollMode(false, true, false), 'mouse');
  assert.equal(logic.scrollMode(false, false, true), 'mouse');
  assert.equal(logic.scrollMode(false, false, false), 'shell');
});

test('shellScrollLines inverts touch drag direction', () => {
  assert.equal(logic.shellScrollLines(3), -3);
  assert.equal(logic.shellScrollLines(-3), 3);
  assert.equal(logic.shellScrollLines(0), 0);
  assert.equal(logic.shellScrollLines(NaN), 0);
  assert.equal(logic.shellScrollLines('2'), -2);
});

test('wheelPixels normalizes pixel, line, and page deltas', () => {
  assert.equal(logic.wheelPixels(120, 0, 24), 120);
  assert.equal(logic.wheelPixels(3, 1, 24), 72);
  assert.equal(logic.wheelPixels(1, 2, 24), 576);
  assert.equal(logic.wheelPixels(1, 2, 0), 576);
  assert.equal(logic.wheelPixels(0, 0, 24), 0);
  assert.equal(logic.wheelPixels(NaN, 0, 24), 0);
  assert.equal(logic.wheelPixels(Infinity, 0, 24), 0);
  assert.equal(logic.wheelPixels(1, 99, 24), 0);
  assert.equal(logic.wheelPixels(-2, 1, 24), -48);
});

test('reduceWheel accumulates, caps, and preserves a remainder', () => {
  assert.deepEqual(shape(logic.reduceWheel(0, 12, 24, 24)), { pending: 12, lines: 0 });
  assert.deepEqual(shape(logic.reduceWheel(12, 12, 24, 24)), { pending: 0, lines: 1 });
  assert.deepEqual(shape(logic.reduceWheel(0, -48, 24, 3)), { pending: 0, lines: -2 });
  assert.deepEqual(shape(logic.reduceWheel(0, 24 * 1000, 24, 24)), {
    pending: 24 * 240 - 24 * 24,
    lines: 24
  });
  assert.deepEqual(shape(logic.reduceWheel(0, -24 * 1000, 24, 24)), {
    pending: -(24 * 240 - 24 * 24),
    lines: -24
  });
  assert.deepEqual(shape(logic.reduceWheel(NaN, NaN, 24, 24)), { pending: 0, lines: 0 });
});



test('skillCatalogFromPayload validates the catalog boundary', () => {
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
  const skills = ['design-change', 'review-council'];
  assert.equal(
    logic.normalizeSkillNames('design change skill', skills),
    'design-change skill');
  assert.equal(
    logic.normalizeSkillNames('review council skill', skills),
    'review-council skill');
  assert.equal(
    logic.normalizeSkillNames('please use the design change skill to review this', skills),
    'please use the design-change skill to review this');
  assert.equal(
    logic.normalizeSkillNames('Design Change Skill', skills),
    'design-change Skill');
  assert.equal(
    logic.normalizeSkillNames('design   change skill', skills),
    'design-change skill');
  assert.equal(
    logic.normalizeSkillNames('(design change skill)', skills),
    '(design-change skill)');
  assert.equal(
    logic.normalizeSkillNames('"design change skill"', skills),
    '"design-change skill"');
  assert.equal(
    logic.normalizeSkillNames('design change skill, then review council skill.', skills),
    'design-change skill, then review-council skill.');
});

test('normalizeSkillNames leaves unknown and near-miss phrases alone', () => {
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
  const skills = ['design-change', 'review-council'];
  const once = logic.normalizeSkillNames('design change skill', skills);
  assert.equal(logic.normalizeSkillNames(once, skills), once);

  const overlapping = ['change', 'design-change'];
  assert.equal(
    logic.normalizeSkillNames('design change skill', overlapping),
    'design-change skill');
  assert.equal(logic.normalizeSkillNames('change skill', overlapping), 'change skill');

  const catalog = ['review-council', 'design-change'];
  logic.normalizeSkillNames('design change skill', catalog);
  assert.equal(catalog.join(','), 'review-council,design-change');

  assert.equal(
    logic.normalizeSkillNames('design change skill', ['design-change', 42, null, '', 'x'.repeat(65)]),
    'design-change skill');
});

test('dictationAction gates skill normalization on the OpenCode context', () => {
  const context = { opencode: true, skills: ['design-change', 'review-council'] };
  assert.deepEqual(shape(logic.dictationAction('design change skill', '', false, 8000, 'en-US', context)), {
    action: 'emit', text: 'design-change skill '
  });
  assert.deepEqual(shape(logic.dictationAction('design change skill', '', true, 8000, 'en-US', context)), {
    action: 'buffer', data: 'design-change skill '
  });
  assert.deepEqual(shape(logic.dictationAction('design change skill', '', false, 8000, 'en-US',
    { opencode: false, skills: context.skills })), {
    action: 'emit', text: 'design change skill '
  });
  assert.deepEqual(shape(logic.dictationAction('design change skill', '', false, 8000, 'en-US')), {
    action: 'emit', text: 'design change skill '
  });
  assert.deepEqual(shape(logic.dictationAction('design change skill', '', false, 8000, 'en-US', null)), {
    action: 'emit', text: 'design change skill '
  });
  assert.deepEqual(shape(logic.dictationAction('design change skill', '', false, 8000, 'en-US',
    { opencode: true, skills: 'nope' })), {
    action: 'emit', text: 'design change skill '
  });
});

test('dictationAction composes normalization with punctuation and submit commands', () => {
  const context = { opencode: true, skills: ['design-change', 'review-council'] };
  assert.deepEqual(shape(logic.dictationAction('design change skill period', '', false, 8000, 'en-US', context)), {
    action: 'emit', text: 'design-change skill. '
  });
  assert.deepEqual(shape(logic.dictationAction('design change skill enter', '', false, 8000, 'en-US', context)), {
    action: 'submit', target: 'pty', text: 'design-change skill'
  });
  assert.deepEqual(shape(logic.dictationAction('design change skill enter', '', true, 8000, 'en-US', context)), {
    action: 'submit', target: 'buffer', text: 'design-change skill'
  });
  assert.deepEqual(shape(logic.dictationAction('review council skill', '', true, 8000, 'en-US', context)), {
    action: 'buffer', data: 'review-council skill '
  });
});

test('promptSpeechText renders form title, fields, descriptions, options, and custom free text', () => {
  const speech = logic.promptSpeechText({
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
