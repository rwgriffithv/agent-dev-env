// Pure client state transitions for the terminal UI. Kept separate from the
// DOM so they can be unit-tested with `node --test`. app.js and voice.js own
// the effects; this file only decides what those effects should be.
(function () {
  'use strict';

  var RemoteDev = window.RemoteDev = window.RemoteDev || {};

  // Count UTF-16 surrogate pairs as one code point so the buffer cap and the
  // visible counter use the same metric.
  function bufferLength(value) {
    value = String(value == null ? '' : value);
    var count = 0;
    for (var index = 0; index < value.length; index += 1) {
      var code = value.charCodeAt(index);
      if (code >= 0xd800 && code <= 0xdbff && index + 1 < value.length) {
        var next = value.charCodeAt(index + 1);
        if (next >= 0xdc00 && next <= 0xdfff) {
          index += 1;
        }
      }
      count += 1;
    }
    return count;
  }

  // Keep a cursor on a code-point boundary. A cursor between the two halves
  // of a surrogate pair is moved before the pair.
  function snapCursor(value, index) {
    value = String(value == null ? '' : value);
    var cursor = Math.floor(Number(index));
    if (!isFinite(cursor) || cursor < 0) {
      cursor = 0;
    }
    if (cursor > value.length) {
      cursor = value.length;
    }
    if (cursor > 0 && cursor < value.length) {
      var before = value.charCodeAt(cursor - 1);
      var after = value.charCodeAt(cursor);
      if (before >= 0xd800 && before <= 0xdbff &&
        after >= 0xdc00 && after <= 0xdfff) {
        cursor -= 1;
      }
    }
    return cursor;
  }

  function previousCursor(value, cursor) {
    if (cursor <= 0) {
      return 0;
    }
    var code = value.charCodeAt(cursor - 1);
    if (code >= 0xdc00 && code <= 0xdfff && cursor >= 2) {
      var high = value.charCodeAt(cursor - 2);
      if (high >= 0xd800 && high <= 0xdbff) {
        return cursor - 2;
      }
    }
    return cursor - 1;
  }

  function nextCursor(value, cursor) {
    if (cursor >= value.length) {
      return value.length;
    }
    var code = value.charCodeAt(cursor);
    if (code >= 0xd800 && code <= 0xdbff && cursor + 1 < value.length) {
      var low = value.charCodeAt(cursor + 1);
      if (low >= 0xdc00 && low <= 0xdfff) {
        return cursor + 2;
      }
    }
    return cursor + 1;
  }

  // Trim to at most maxCodePoints code points without splitting a surrogate
  // pair. A non-positive or invalid cap yields an empty string.
  function truncateCodePoints(value, maxCodePoints) {
    value = String(value == null ? '' : value);
    var max = Math.floor(Number(maxCodePoints));
    if (!isFinite(max) || max <= 0) {
      return '';
    }
    var count = 0;
    for (var index = 0; index < value.length; index += 1) {
      var width = 1;
      var code = value.charCodeAt(index);
      if (code >= 0xd800 && code <= 0xdbff && index + 1 < value.length) {
        var next = value.charCodeAt(index + 1);
        if (next >= 0xdc00 && next <= 0xdfff) {
          width = 2;
        }
      }
      if (count + 1 > max) {
        return value.substring(0, index);
      }
      count += 1;
      if (width === 2) {
        index += 1;
      }
    }
    return value;
  }

  var ANSI_CSI = /(?:\u001b\[|\u009b)[0-?]*[ -/]*[@-~]/g;
  var ANSI_OSC = /(?:\u001b\]|\u009d)[^\u0007\u001b]*(?:\u0007|\u001b\\)/g;
  var ANSI_TWO_CHAR = /\u001b[()#%][0-9A-Za-z]?|\u001b[=>78DMEHc]/g;
  var CONTROL_CHARS = /[\u0000-\u001f\u007f-\u009f]/g;
  var WHITESPACE = /\s+/g;

  // Dictation is normally plain, but the buffer must not depend on that. Strip
  // complete CSI/OSC sequences and selected two-byte escapes, neutralize every
  // remaining C0/DEL/C1 control, collapse whitespace, and trim. An incomplete
  // escape loses its ESC and leaves harmless payload text; no control byte
  // survives.
  function sanitizeTranscript(text) {
    return String(text == null ? '' : text)
      .replace(ANSI_CSI, '')
      .replace(ANSI_OSC, '')
      .replace(ANSI_TWO_CHAR, '')
      .replace(CONTROL_CHARS, ' ')
      .replace(WHITESPACE, ' ')
      .trim();
  }

  // The pinned ASR model has an uppercase vocabulary and no case information.
  // Lowercase only segments whose letters are entirely uppercase so terminal
  // commands and dictated prose stay natural without discarding mixed-case
  // output if a future model returns it. The speech service itself preserves
  // the engine's casing.
  function normalizeTranscriptCase(text) {
    var value = String(text == null ? '' : text);
    if (value !== value.toUpperCase() || value === value.toLowerCase()) {
      return value;
    }
    return value.toLowerCase();
  }

  // Spoken punctuation commands are matched only at the end of a finalized
  // segment. Longest phrases first so "exclamation point" is not mistaken for
  // a shorter command. English only: the recognition language gates this table.
  var PUNCTUATION_COMMANDS = [
    ['exclamation point', '!'],
    ['exclamation mark', '!'],
    ['question mark', '?'],
    ['full stop', '.'],
    ['semicolon', ';'],
    ['period', '.'],
    ['comma', ','],
    ['colon', ':']
  ];

  var PUNCTUATION_ALTERNATIVES = [];
  var PUNCTUATION_BY_PHRASE = {};
  for (var punctuationIndex = 0; punctuationIndex < PUNCTUATION_COMMANDS.length; punctuationIndex += 1) {
    PUNCTUATION_ALTERNATIVES.push(PUNCTUATION_COMMANDS[punctuationIndex][0]);
    PUNCTUATION_BY_PHRASE[PUNCTUATION_COMMANDS[punctuationIndex][0]] =
      PUNCTUATION_COMMANDS[punctuationIndex][1];
  }

  // A trailing mark on the command itself is tolerated because the engine may
  // transcribe a spoken "Period." as a sentence.
  var PUNCTUATION_END = new RegExp(
    '(?:^|\\s)(' + PUNCTUATION_ALTERNATIVES.join('|') + ')\\s*[.,!?;:]?\\s*$',
    'i'
  );

  // Convert a terminal spoken command in an already-sanitized finalized
  // segment. Other languages pass through unchanged. The command must be the
  // last word or phrase, so "a period of time" is not changed. A sentence that
  // legitimately ends with the word is a known false positive; the buffer stays
  // editable and "full stop" is the unambiguous alternative.
  function punctuateTranscript(text, lang) {
    var value = String(text == null ? '' : text).trim();
    if (!value) {
      return '';
    }
    var language = String(lang == null ? '' : lang).toLowerCase();
    if (language.indexOf('en') !== 0) {
      return value;
    }
    var match = PUNCTUATION_END.exec(value);
    if (!match) {
      return value;
    }
    var symbol = PUNCTUATION_BY_PHRASE[match[1].toLowerCase()];
    if (!symbol) {
      return value;
    }
    var prefix = value.substring(0, match.index).replace(/\s+$/, '');
    if (!prefix) {
      return symbol;
    }
    var last = prefix.charAt(prefix.length - 1);
    // Existing sentence-ending punctuation wins; never produce "?." or "!.".
    if (last === '.' || last === '!' || last === '?') {
      return prefix;
    }
    // A weaker trailing mark is replaced by the explicitly spoken command.
    if (last === ',' || last === ';' || last === ':') {
      return prefix.replace(/[\s,;:]+$/, '') + symbol;
    }
    return prefix + symbol;
  }

  // Label for the visible buffer counter. There is no infinity mode.
  function bufferCountLabel(count, maxChars) {
    var current = Math.floor(Number(count));
    var cap = Math.floor(Number(maxChars));
    if (!isFinite(current) || current < 0) {
      current = 0;
    }
    if (!isFinite(cap) || cap < 0) {
      cap = 0;
    }
    return current + '/' + cap;
  }

  // Decide how one finalized dictation segment enters the input path. This
  // keeps Buffer/PTY routing pure and testable; app.js owns the effects.
  // Returns:
  //   none   drop the segment (empty)
  //   clear  clear the current input line in either PTY or Buffer mode
  //   emit   send text to the PTY without Enter (Buffer off, ordinary text)
  //   buffer append data to the visible box without submitting (Buffer on)
  //   submit send text to target and press Enter once
  //   limit  the Buffer-on segment would overflow; change nothing
  //          (submit: true when a submit segment was refused)
  // A spoken enter, send, or submit at the end of a finalized segment submits
  // the preceding text in both modes. The command word (and optional engine
  // punctuation) is removed; an empty remainder means a bare Enter. "return"
  // is ordinary text.
  var SUBMIT_COMMAND = /(?:^|\s)(?:enter|send|submit)[.,!?;:]*\s*$/i;

  // A clear command is recognized only when the whole finalized segment is the
  // single word "clear", ignoring case and optional engine punctuation. This
  // runs before submit stripping so "clear send" stays ordinary submit text.
  var CLEAR_COMMAND = /^clear[.,!?;:]*$/i;

  function isClearCommand(text) {
    return CLEAR_COMMAND.test(String(text == null ? '' : text).trim());
  }

  function stripSubmitCommand(clean) {
    var match = SUBMIT_COMMAND.exec(clean);
    if (!match) {
      return null;
    }
    return clean.substring(0, match.index).replace(/\s+$/, '');
  }

  // Pauses are not word separators. A voice segment appends at the end of the
  // visible buffer, so add one boundary space when the existing text does not
  // already end in whitespace. This is a single boundary check, not a joiner.
  function needsBoundarySpace(current) {
    current = String(current == null ? '' : current);
    return current !== '' && !/\s$/.test(current);
  }

  // The whole append must fit. Both sides of the comparison use code points,
  // matching bufferEdit and the visible counter.
  function bufferFits(current, addition, maxChars) {
    return bufferLength(current) + bufferLength(addition) <= bufferCap(maxChars);
  }

  // Escape a literal for use inside a RegExp. Skill IDs come from the
  // same-origin catalog, but a malformed payload must not compile a hostile
  // pattern.
  function escapeRegExp(value) {
    return String(value).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  }

  // Parse the authenticated /api/skills payload. Returns null for a malformed
  // shape (treated as a failed refresh) and [] for a valid empty catalog.
  function skillCatalogFromPayload(payload) {
    if (!payload || typeof payload !== 'object' || !Array.isArray(payload.skills)) {
      return null;
    }
    var skills = [];
    for (var index = 0; index < payload.skills.length; index += 1) {
      var id = payload.skills[index];
      if (typeof id === 'string' && id.length > 0 && id.length <= 64) {
        skills.push(id);
      }
    }
    return skills;
  }

  // Rewrite a spoken skill name to the exact registered kebab-case ID when it
  // is followed by the standalone word "skill". Only known IDs match, so
  // ordinary prose is left alone; surrounding text and the word "skill" are
  // preserved. The helper is pure, idempotent, and never mutates the catalog.
  function normalizeSkillNames(text, skills) {
    var value = String(text == null ? '' : text);
    if (!value || !Array.isArray(skills)) {
      return value;
    }
    var ids = [];
    for (var skillIndex = 0; skillIndex < skills.length; skillIndex += 1) {
      var candidate = skills[skillIndex];
      if (typeof candidate === 'string' && candidate.length > 0 && candidate.length <= 64) {
        ids.push(candidate);
      }
    }
    // Longest first keeps overlapping IDs deterministic when one spoken form
    // is a sub-phrase of another.
    ids.sort(function (left, right) {
      return right.length - left.length;
    });
    for (var index = 0; index < ids.length; index += 1) {
      var id = ids[index];
      var words = id.split('-');
      var namePattern = '';
      for (var wordIndex = 0; wordIndex < words.length; wordIndex += 1) {
        if (wordIndex > 0) {
          namePattern += '\\s+';
        }
        namePattern += escapeRegExp(words[wordIndex]);
      }
      var matcher = new RegExp(
        "(^|[^\\w-])(" + namePattern + ")(\\s+skill)(?![\\w'-])",
        'gi'
      );
      value = value.replace(matcher, function (_match, lead, _spoken, suffix) {
        return lead + id + suffix;
      });
    }
    return value;
  }

  // Dictation context is optional. A missing or malformed options object must
  // behave exactly like a call without options.
  function dictationOptions(options) {
    if (!options || typeof options !== 'object') {
      return { opencode: false, skills: [] };
    }
    return {
      opencode: options.opencode === true,
      skills: Array.isArray(options.skills) ? options.skills : []
    };
  }

  function dictationAction(transcript, current, fullBuffer, maxChars, lang, options) {
    var context = dictationOptions(options);
    var sanitized = normalizeTranscriptCase(sanitizeTranscript(transcript));
    if (!sanitized) {
      return { action: 'none' };
    }
    if (isClearCommand(sanitized)) {
      return { action: 'clear' };
    }
    // Strip the command before punctuation conversion so "period send" still
    // becomes "period" → "." and then submits.
    var submitted = stripSubmitCommand(sanitized);
    var source = submitted === null ? sanitized : submitted;
    var formatted = punctuateTranscript(source, lang);
    if (formatted && context.opencode) {
      formatted = normalizeSkillNames(formatted, context.skills);
    }
    current = String(current == null ? '' : current);

    if (submitted !== null) {
      if (!fullBuffer) {
        return { action: 'submit', target: 'pty', text: formatted };
      }
      var prefix = formatted && needsBoundarySpace(current) ? ' ' : '';
      var payload = prefix + formatted;
      if (!bufferFits(current, payload, maxChars)) {
        return { action: 'limit', submit: true };
      }
      return { action: 'submit', target: 'buffer', text: payload };
    }

    if (!formatted) {
      return { action: 'none' };
    }
    var data = formatted + ' ';
    if (!fullBuffer) {
      // Off mode has no retained buffer and no cap: the segment is emitted
      // immediately and the PTY owns the line state.
      return { action: 'emit', text: data };
    }
    var appended = (needsBoundarySpace(current) ? ' ' : '') + data;
    if (!bufferFits(current, appended, maxChars)) {
      return { action: 'limit' };
    }
    return { action: 'buffer', data: appended };
  }

  // OpenCode prompt speech and routing helpers. Prompt frames are structured
  // events from the read-only voice relay; the pure helpers validate them,
  // strip controls, bound their size, and decide whether dictation belongs to
  // the composer or must be held for a permission prompt.
  var MAX_PROMPT_FIELDS = 16;
  var MAX_PROMPT_OPTIONS = 24;
  var MAX_PROMPT_FIELD_CHARS = 500;
  var MAX_PROMPT_SPEECH_CHARS = 4000;

  function promptText(value, max) {
    return truncateCodePoints(sanitizeTranscript(value), max);
  }

  function promptSentence(value, max) {
    var text = promptText(value, max);
    if (!text) {
      return '';
    }
    var last = text.charAt(text.length - 1);
    if (last !== '.' && last !== '!' && last !== '?') {
      text += '.';
    }
    return text;
  }

  function promptSpeechText(frame) {
    if (!frame || typeof frame !== 'object' || frame.action !== 'open' ||
      (frame.kind !== 'form' && frame.kind !== 'permission') ||
      typeof frame.id !== 'string' || !frame.id ||
      typeof frame.sessionID !== 'string' || !frame.sessionID) {
      return '';
    }
    var parts = [];
    if (frame.kind === 'form') {
      parts.push(promptSentence(frame.title, MAX_PROMPT_FIELD_CHARS) || 'OpenCode question.');
      var fields = Array.isArray(frame.fields) ? frame.fields : [];
      var fieldLimit = Math.min(fields.length, MAX_PROMPT_FIELDS);
      for (var fieldIndex = 0; fieldIndex < fieldLimit; fieldIndex += 1) {
        var field = fields[fieldIndex];
        if (!field || typeof field !== 'object') {
          continue;
        }
        var fieldTitle = promptSentence(field.title, MAX_PROMPT_FIELD_CHARS);
        if (fieldTitle) {
          parts.push(fieldTitle);
        }
        var fieldDescription = promptSentence(field.description, MAX_PROMPT_FIELD_CHARS);
        if (fieldDescription) {
          parts.push(fieldDescription);
        }
        if (field.type === 'multiselect') {
          parts.push('Multiple choices are allowed.');
        }
        var options = Array.isArray(field.options) ? field.options : [];
        var optionLimit = Math.min(options.length, MAX_PROMPT_OPTIONS);
        for (var optionIndex = 0; optionIndex < optionLimit; optionIndex += 1) {
          var option = options[optionIndex];
          if (!option || typeof option !== 'object') {
            continue;
          }
          var label = promptText(option.label, MAX_PROMPT_FIELD_CHARS);
          if (!label) {
            continue;
          }
          var optionText = promptSentence('Option ' + (optionIndex + 1) + ': ' + label, MAX_PROMPT_FIELD_CHARS + 32);
          if (optionText) {
            parts.push(optionText);
          }
          var optionDescription = promptSentence(option.description, MAX_PROMPT_FIELD_CHARS);
          if (optionDescription) {
            parts.push(optionDescription);
          }
        }
        if (field.custom === true) {
          parts.push('You can type your own answer.');
        }
      }
    } else {
      var actionName = promptSentence(frame.actionName, MAX_PROMPT_FIELD_CHARS);
      parts.push(actionName ? 'Permission requested: ' + actionName : 'Permission requested.');
      var resources = Array.isArray(frame.resources) ? frame.resources : [];
      var resourceItems = [];
      var resourceLimit = Math.min(resources.length, 8);
      for (var resourceIndex = 0; resourceIndex < resourceLimit; resourceIndex += 1) {
        var resource = promptText(resources[resourceIndex], MAX_PROMPT_FIELD_CHARS);
        if (resource) {
          resourceItems.push(resource);
        }
      }
      if (resourceItems.length > 0) {
        parts.push('Resource' + (resourceItems.length === 1 ? '' : 's') + ': ' + resourceItems.join(', ') + '.');
      }
      var message = promptSentence(frame.message, MAX_PROMPT_FIELD_CHARS);
      if (message) {
        parts.push(message);
      }
      parts.push(frame.alwaysAllow === true
        ? 'Options: Allow once, Always allow, or Reject.'
        : 'Options: Allow once, or Reject.');
    }
    return truncateCodePoints(parts.join(' '), MAX_PROMPT_SPEECH_CHARS);
  }

  function promptRoute(frame, options) {
    if (!frame || typeof frame !== 'object' || frame.action !== 'open' ||
      (frame.kind !== 'form' && frame.kind !== 'permission') ||
      typeof frame.id !== 'string' || !frame.id ||
      typeof frame.sessionID !== 'string' || !frame.sessionID) {
      return 'pass';
    }
    if (!options || typeof options !== 'object' ||
      options.opencode !== true || options.buffer === true) {
      return 'pass';
    }
    return frame.kind === 'form' ? 'dismiss-form' : 'hold-permission';
  }

  // A buffer state is {text, cursor, kill}. The cursor is a UTF-16 index
  // snapped to a code-point boundary; kill is the most recent cut for Ctrl-Y.
  function normalizeBufferState(state) {
    var text = String(state && state.text != null ? state.text : '');
    var cursor = state && state.cursor != null ? state.cursor : text.length;
    var kill = String(state && state.kill != null ? state.kill : '');
    return {
      text: text,
      cursor: snapCursor(text, cursor),
      kill: kill
    };
  }

  function bufferCap(maxChars) {
    var cap = Math.floor(Number(maxChars));
    if (!isFinite(cap) || cap < 0) {
      cap = 0;
    }
    return cap;
  }

  // Line breaks and C0/DEL/C1 controls in pasted text become spaces. Line
  // breaks must not turn an explicit send into an implicit Enter; control
  // bytes must not reach the PTY when the buffer is sent.
  function normalizePaste(value) {
    return String(value == null ? '' : value)
      .replace(/\r\n|\r|\n/g, ' ')
      .replace(/[\u0000-\u001f\u007f-\u009f]/g, ' ');
  }

  // Insert literal text at the cursor. Unlike bufferEdit, this never interprets
  // control bytes; paste normalizes line breaks and controls before calling it.
  function insertBufferText(state, insertion, maxChars) {
    var current = normalizeBufferState(state);
    insertion = String(insertion == null ? '' : insertion);
    if (!insertion) {
      return {
        text: current.text,
        cursor: current.cursor,
        kill: current.kill,
        action: 'none'
      };
    }
    var cap = bufferCap(maxChars);
    var room = cap - bufferLength(current.text);
    if (room <= 0) {
      return {
        text: current.text,
        cursor: current.cursor,
        kill: current.kill,
        action: 'limit'
      };
    }
    var fitted = truncateCodePoints(insertion, room);
    if (!fitted) {
      return {
        text: current.text,
        cursor: current.cursor,
        kill: current.kill,
        action: 'limit'
      };
    }
    return {
      text: current.text.substring(0, current.cursor) + fitted +
        current.text.substring(current.cursor),
      cursor: current.cursor + fitted.length,
      kill: current.kill,
      action: fitted.length < insertion.length ? 'limit' : 'none'
    };
  }

  function deleteBeforeCursor(state) {
    var current = normalizeBufferState(state);
    if (current.cursor <= 0) {
      return { text: current.text, cursor: 0, kill: current.kill, action: 'none' };
    }
    var start = previousCursor(current.text, current.cursor);
    return {
      text: current.text.substring(0, start) + current.text.substring(current.cursor),
      cursor: start,
      kill: current.kill,
      action: 'none'
    };
  }

  function deleteAtCursor(state) {
    var current = normalizeBufferState(state);
    if (current.cursor >= current.text.length) {
      return {
        text: current.text,
        cursor: current.cursor,
        kill: current.kill,
        action: 'none'
      };
    }
    var end = nextCursor(current.text, current.cursor);
    return {
      text: current.text.substring(0, current.cursor) + current.text.substring(end),
      cursor: current.cursor,
      kill: current.kill,
      action: 'none'
    };
  }

  function cutToEnd(state) {
    var current = normalizeBufferState(state);
    if (current.cursor >= current.text.length) {
      return {
        text: current.text,
        cursor: current.cursor,
        kill: current.kill,
        action: 'none'
      };
    }
    return {
      text: current.text.substring(0, current.cursor),
      cursor: current.cursor,
      kill: current.text.substring(current.cursor),
      action: 'none'
    };
  }

  function cutToStart(state) {
    var current = normalizeBufferState(state);
    if (current.cursor <= 0) {
      return { text: current.text, cursor: 0, kill: current.kill, action: 'none' };
    }
    return {
      text: current.text.substring(current.cursor),
      cursor: 0,
      kill: current.text.substring(0, current.cursor),
      action: 'none'
    };
  }

  // Cut the previous word and any whitespace before it. A cursor at the start,
  // or after only whitespace, cuts that whitespace without failing.
  function cutPreviousWord(state) {
    var current = normalizeBufferState(state);
    if (current.cursor <= 0) {
      return { text: current.text, cursor: 0, kill: current.kill, action: 'none' };
    }
    var start = current.cursor;
    while (start > 0 && /\s/.test(current.text.charAt(start - 1))) {
      start -= 1;
    }
    while (start > 0 && !/\s/.test(current.text.charAt(start - 1))) {
      start -= 1;
    }
    if (start === current.cursor) {
      return {
        text: current.text,
        cursor: current.cursor,
        kill: current.kill,
        action: 'none'
      };
    }
    return {
      text: current.text.substring(0, start) + current.text.substring(current.cursor),
      cursor: start,
      kill: current.text.substring(start, current.cursor),
      action: 'none'
    };
  }

  // Exact escape sequences that move the buffer cursor. Unknown sequences are
  // swallowed by escapeSequenceLength so their payload never becomes text.
  var ESCAPE_ACTIONS = {
    '\u001b[D': 'left',
    '\u001bOD': 'left',
    '\u001b[C': 'right',
    '\u001bOC': 'right',
    '\u001b[H': 'start',
    '\u001bOH': 'start',
    '\u001b[1~': 'start',
    '\u001b[7~': 'start',
    '\u001b[F': 'end',
    '\u001bOF': 'end',
    '\u001b[4~': 'end',
    '\u001b[8~': 'end',
    '\u001b[3~': 'delete'
  };

  // String controls (OSC, DCS, APC, PM, SOS) carry terminal replies such as
  // OSC 10/11 color reports. They end with BEL (OSC only) or ST. Return the
  // index just past a complete sequence, or 0 when it is not a string control
  // or has no terminator yet.
  function stringControlEnd(data, index) {
    var length = data.length;
    if (index >= length) {
      return 0;
    }
    var code = data.charCodeAt(index);
    var kind;
    if (code === 0x1b) {
      kind = data.charAt(index + 1);
      if (kind !== ']' && kind !== 'P' && kind !== '_' && kind !== '^' && kind !== 'X') {
        return 0;
      }
      index += 2;
    } else if (code === 0x9d) {
      kind = ']';
      index += 1;
    } else if (code === 0x90) {
      kind = 'P';
      index += 1;
    } else if (code === 0x9f) {
      kind = '_';
      index += 1;
    } else if (code === 0x9e) {
      kind = '^';
      index += 1;
    } else if (code === 0x98) {
      kind = 'X';
      index += 1;
    } else {
      return 0;
    }
    while (index < length) {
      var next = data.charCodeAt(index);
      if (kind === ']' && next === 0x07) {
        return index + 1;
      }
      if (next === 0x1b && data.charAt(index + 1) === '\\') {
        return index + 2;
      }
      if (next === 0x9c) {
        return index + 1;
      }
      index += 1;
    }
    return 0;
  }

  // True when the whole chunk is one or more complete string-control replies.
  // xterm.js uses these for terminal reports; they are protocol replies, not
  // user text, so Buffer mode should forward them to the PTY.
  function isTerminalReply(data) {
    data = String(data == null ? '' : data);
    if (!data) {
      return false;
    }
    var index = 0;
    while (index < data.length) {
      var end = stringControlEnd(data, index);
      if (!end) {
        return false;
      }
      index = end;
    }
    return true;
  }

  function escapeSequenceLength(data, index) {
    var length = data.length;
    if (index + 1 >= length) {
      return 1;
    }
    var kind = data.charAt(index + 1);
    if (kind === '[') {
      var cursor = index + 2;
      while (cursor < length) {
        var code = data.charCodeAt(cursor);
        if (code >= 0x40 && code <= 0x7e) {
          return cursor - index + 1;
        }
        cursor += 1;
        if (cursor - index > 32) {
          return cursor - index;
        }
      }
      return length - index;
    }
    if (kind === 'O') {
      return Math.min(3, length - index);
    }
    var stringEnd = stringControlEnd(data, index);
    if (stringEnd) {
      return stringEnd - index;
    }
    if (kind === ']' || kind === 'P' || kind === '_' || kind === '^' || kind === 'X') {
      // Incomplete string control: swallow the rest instead of treating its
      // payload as buffer text.
      return length - index;
    }
    return Math.min(2, length - index);
  }

  // bufferEdit applies one xterm input chunk to the visible buffer state.
  // Printable text is inserted at the cursor. Readline controls edit locally;
  // every other control key is a no-op. Only Enter emits a send.
  function bufferEdit(state, data, maxChars) {
    var current = normalizeBufferState(state);
    data = String(data == null ? '' : data);
    if (!data) {
      return {
        text: current.text,
        cursor: current.cursor,
        kill: current.kill,
        action: 'none'
      };
    }
    var limited = false;
    var index = 0;
    while (index < data.length) {
      var code = data.charCodeAt(index);
      var character = data.charAt(index);

      if (character === '\r' || character === '\n') {
        return {
          text: '',
          cursor: 0,
          kill: current.kill,
          action: 'send-stay',
          payload: current.text + '\r'
        };
      }
      if (character === '\u007f' || character === '\b') {
        current = deleteBeforeCursor(current);
        index += 1;
        continue;
      }
      if (code === 0x1b) {
        var length = escapeSequenceLength(data, index);
        var action = ESCAPE_ACTIONS[data.substring(index, index + length)] || 'none';
        if (action === 'left') {
          current.cursor = previousCursor(current.text, current.cursor);
        } else if (action === 'right') {
          current.cursor = nextCursor(current.text, current.cursor);
        } else if (action === 'start') {
          current.cursor = 0;
        } else if (action === 'end') {
          current.cursor = current.text.length;
        } else if (action === 'delete') {
          current = deleteAtCursor(current);
        }
        index += length;
        continue;
      }
      if (code < 0x20) {
        switch (code) {
          case 0x01:
            current.cursor = 0;
            break;
          case 0x02:
            current.cursor = previousCursor(current.text, current.cursor);
            break;
          case 0x04:
            current = deleteAtCursor(current);
            break;
          case 0x05:
            current.cursor = current.text.length;
            break;
          case 0x06:
            current.cursor = nextCursor(current.text, current.cursor);
            break;
          case 0x0b:
            current = cutToEnd(current);
            break;
          case 0x15:
            current = cutToStart(current);
            break;
          case 0x17:
            current = cutPreviousWord(current);
            break;
          case 0x19:
            var yanked = insertBufferText(current, current.kill, maxChars);
            current = {
              text: yanked.text,
              cursor: yanked.cursor,
              kill: yanked.kill
            };
            if (yanked.action === 'limit') {
              limited = true;
            }
            break;
          default:
            break;
        }
        index += 1;
        continue;
      }
      if (code >= 0x7f && code <= 0x9f) {
        var controlEnd = stringControlEnd(data, index);
        index = controlEnd || index + 1;
        continue;
      }

      var start = index;
      while (index < data.length) {
        var next = data.charCodeAt(index);
        if (next < 0x20 || (next >= 0x7f && next <= 0x9f)) {
          break;
        }
        index += 1;
      }
      var inserted = insertBufferText(current, data.substring(start, index), maxChars);
      current = {
        text: inserted.text,
        cursor: inserted.cursor,
        kill: inserted.kill
      };
      if (inserted.action === 'limit') {
        limited = true;
      }
    }
    return {
      text: current.text,
      cursor: current.cursor,
      kill: current.kill,
      action: limited ? 'limit' : 'none'
    };
  }

  function pasteBuffer(state, pasted, maxChars) {
    return insertBufferText(state, normalizePaste(pasted), maxChars);
  }

  // Split a send-stay payload into the visible text and the Enter key. The
  // browser sends them as separate frames so a TUI composer submits the text
  // instead of treating the whole payload as a paste with a newline.
  function bufferSubmitFrames(payload) {
    payload = String(payload == null ? '' : payload);
    if (payload.charAt(payload.length - 1) === '\r') {
      return { text: payload.substring(0, payload.length - 1), enter: true };
    }
    return { text: payload, enter: false };
  }

  var MAX_PENDING_SCROLL_LINES = 240;
  var WHEEL_LINE_PIXELS = 24;
  var WHEEL_MAX_ROWS = 1000;

  // Scroll routing: alternate-screen apps own the wheel; mouse-tracking apps
  // (including the live xterm class) own it too; only a plain shell uses the
  // server-side tmux scrollback path.
  function scrollMode(alternate, mouse, mouseEventsActive) {
    if (alternate) {
      return 'tui';
    }
    if (mouse || mouseEventsActive) {
      return 'mouse';
    }
    return 'shell';
  }

  // Touch drags are reported as positive lines when the finger moves up. The
  // server uses positive lines for older output, so the sign is inverted.
  function shellScrollLines(lines) {
    var value = Number(lines);
    if (!isFinite(value) || value === 0) {
      return 0;
    }
    return -Math.trunc(value);
  }

  // Normalize a wheel delta to pixels. Line mode uses a fixed 24px line; page
  // mode is exactly one page (rows * line), not two. Unknown modes and
  // non-finite values produce no scroll.
  function wheelPixels(deltaY, deltaMode, rows) {
    var value = Number(deltaY);
    if (!isFinite(value) || value === 0) {
      return 0;
    }
    var rowCount = Math.floor(Number(rows));
    if (!isFinite(rowCount) || rowCount < 1) {
      rowCount = 24;
    }
    if (rowCount > WHEEL_MAX_ROWS) {
      rowCount = WHEEL_MAX_ROWS;
    }
    var mode = Number(deltaMode);
    if (mode === 0) {
      return value;
    }
    if (mode === 1) {
      return value * WHEEL_LINE_PIXELS;
    }
    if (mode === 2) {
      return value * WHEEL_LINE_PIXELS * rowCount;
    }
    return 0;
  }

  // Accumulate wheel pixels and emit whole lines. Positive output means older
  // output. Pending pixels are capped at the documented bound and overflow is
  // dropped intentionally; the remainder is retained for the next frame.
  function reduceWheel(pending, delta, pixelsPerLine, maxLines) {
    var pixelsPer = Math.floor(Number(pixelsPerLine));
    if (!isFinite(pixelsPer) || pixelsPer <= 0) {
      pixelsPer = WHEEL_LINE_PIXELS;
    }
    var lineCap = Math.floor(Number(maxLines));
    if (!isFinite(lineCap) || lineCap <= 0) {
      lineCap = 24;
    }
    var accumulated = Number(pending);
    if (!isFinite(accumulated)) {
      accumulated = 0;
    }
    var change = Number(delta);
    if (!isFinite(change)) {
      change = 0;
    }
    var total = accumulated + change;
    var pixelCap = pixelsPer * MAX_PENDING_SCROLL_LINES;
    if (total > pixelCap) {
      total = pixelCap;
    } else if (total < -pixelCap) {
      total = -pixelCap;
    }
    var lines = Math.trunc(total / pixelsPer);
    if (lines > lineCap) {
      lines = lineCap;
    } else if (lines < -lineCap) {
      lines = -lineCap;
    }
    return {
      pending: total - lines * pixelsPer,
      lines: lines
    };
  }

  // closeOutcome maps a WebSocket close code to what the UI should show. The
  // caller applies the result; this keeps the reconnect state machine testable.
  function closeOutcome(code, attempt, maxRetries) {
    var outcome = {
      attempt: attempt,
      text: '',
      showReconnect: false,
      showReset: false,
      reconnectLabel: '',
      login: false,
      probe: false,
      schedule: false,
      takeover: false
    };

    if (code === 4001) {
      outcome.text = 'Another tab or device took over this session.';
      outcome.showReconnect = true;
      outcome.reconnectLabel = 'Take over';
      outcome.takeover = true;
      return outcome;
    }
    if (code === 4000) {
      outcome.text = 'Disconnected after inactivity. Reconnect to attach the shell again.';
      outcome.showReconnect = true;
      outcome.showReset = true;
      return outcome;
    }
    if (code === 4002) {
      outcome.text = 'The terminal could not be started. Check the container logs.';
      outcome.showReset = true;
      return outcome;
    }
    if (code === 4003) {
      outcome.attempt = attempt + 1;
      outcome.text = 'Session expired. Reconnecting…';
      outcome.showReconnect = true;
      outcome.schedule = true;
      return outcome;
    }
    if (code === 4004) {
      outcome.text = 'Your session is no longer valid. Sign in again.';
      outcome.login = true;
      return outcome;
    }
    if (code === 4005) {
      outcome.text = 'The shell session ended. Reconnect to attach again.';
      outcome.showReconnect = true;
      outcome.showReset = true;
      return outcome;
    }
    if (code === 4006) {
      outcome.text = 'Terminal input was paused because scroll copy mode could not be cancelled. Reconnect to continue.';
      outcome.showReconnect = true;
      return outcome;
    }

    outcome.attempt = attempt + 1;
    outcome.text = 'Reconnecting…';
    outcome.showReconnect = true;
    if (code === 1006 && outcome.attempt > maxRetries) {
      // The upgrade failed often enough that the session may be gone. Probe
      // once; Resolve refreshes if possible, and only a 401/403 navigates.
      outcome.probe = true;
      return outcome;
    }
    outcome.schedule = true;
    return outcome;
  }

  RemoteDev.logic = {
    bufferLength: bufferLength,
    snapCursor: snapCursor,
    sanitizeTranscript: sanitizeTranscript,
    normalizeTranscriptCase: normalizeTranscriptCase,
    punctuateTranscript: punctuateTranscript,
    normalizeSkillNames: normalizeSkillNames,
    skillCatalogFromPayload: skillCatalogFromPayload,
    bufferCountLabel: bufferCountLabel,
    dictationAction: dictationAction,
    promptSpeechText: promptSpeechText,
    promptRoute: promptRoute,
    isTerminalReply: isTerminalReply,
    bufferEdit: bufferEdit,
    pasteBuffer: pasteBuffer,
    bufferSubmitFrames: bufferSubmitFrames,
    scrollMode: scrollMode,
    shellScrollLines: shellScrollLines,
    wheelPixels: wheelPixels,
    reduceWheel: reduceWheel,
    closeOutcome: closeOutcome
  };
})();
