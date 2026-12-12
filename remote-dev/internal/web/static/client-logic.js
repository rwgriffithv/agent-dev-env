// Pure client state transitions for the terminal UI. Kept separate from the
// DOM so they can be unit-tested with `node --test`. app.js and voice.js own
// the effects; this file only decides what those effects should be.
(function () {
  'use strict';

  var RemoteDev = window.RemoteDev = window.RemoteDev || {};

  function trimLastCodePoint(value) {
    if (!value) {
      return value;
    }
    var end = value.length;
    var last = value.charCodeAt(end - 1);
    if (last >= 0xdc00 && last <= 0xdfff && end >= 2) {
      var previous = value.charCodeAt(end - 2);
      if (previous >= 0xd800 && previous <= 0xdbff) {
        return value.substring(0, end - 2);
      }
    }
    return value.substring(0, end - 1);
  }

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

  var OPENING_END = /[\(\{\["'“‘«‹]$/;
  var CLOSING_START = /^[,.!?;:\)\]\}”’»›。，、！？：；）】」』…]/;

  // Join two dictation segments. Pauses are not word separators, so add one
  // space unless an edge is already whitespace or the punctuation supplies the
  // separation. The helper does not sanitize; callers pass clean text.
  function dictationJoiner(current, transcript) {
    current = String(current == null ? '' : current);
    transcript = String(transcript == null ? '' : transcript);
    if (!current.trim() || !transcript.trim()) {
      return '';
    }
    if (/\s$/.test(current) || OPENING_END.test(current)) {
      return '';
    }
    if (/^\s/.test(transcript) || CLOSING_START.test(transcript)) {
      return '';
    }
    return ' ';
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
  //   none   drop the segment (empty after sanitization)
  //   pty    send text followed by Enter
  //   buffer append data to the visible box without submitting
  //   limit  near-full buffer; do not append
  function dictationAction(transcript, current, fullBuffer, maxChars) {
    var clean = sanitizeTranscript(transcript);
    if (!clean) {
      return { action: 'none' };
    }
    if (!fullBuffer) {
      return { action: 'pty', text: clean };
    }
    current = String(current == null ? '' : current);
    var cap = Math.floor(Number(maxChars));
    if (!isFinite(cap)) {
      cap = 0;
    }
    var separator = dictationJoiner(current, clean);
    // A separator must not consume the last free slot: the transcript would be
    // dropped and the buffer would show only a space. Refuse the segment and
    // let the UI report the near-full buffer.
    if (separator && cap - bufferLength(current) <= bufferLength(separator)) {
      return { action: 'limit' };
    }
    return { action: 'buffer', data: separator + clean };
  }

  // reduceFullBuffer applies one xterm input chunk to the visible full-buffer
  // value. Actions:
  //   none             update the box only
  //   send-stay        send payload, clear the box, stay in full-buffer mode
  //   send-then-action send payload, then actionPayload, clear the box
  //   action           send payload as an action, leave the box unchanged
  //   limit            show the truncated value and warn; never send
  function reduceFullBuffer(value, data, maxChars) {
    value = value || '';
    data = data || '';
    var cap = Math.floor(Number(maxChars));
    if (!isFinite(cap)) {
      cap = 0;
    }
    if (!data) {
      return { value: value, action: 'none' };
    }

    // IME mirror and backspace arrive as one or more \u007f followed by
    // replacement text. Apply them to the box, not the PTY, and cap the
    // replacement so this path cannot bypass the buffer limit.
    var erase = 0;
    while (erase < data.length && data.charAt(erase) === '\u007f') {
      erase += 1;
    }
    if (erase > 0) {
      var next = value;
      for (var index = 0; index < erase; index += 1) {
        next = trimLastCodePoint(next);
      }
      var remainder = data.substring(erase);
      if (!remainder) {
        return { value: next, action: 'none' };
      }
      var room = cap - bufferLength(next);
      if (room <= 0) {
        return { value: next, action: 'limit' };
      }
      var replacement = truncateCodePoints(remainder, room);
      if (replacement.length < remainder.length) {
        return { value: next + replacement, action: 'limit' };
      }
      return { value: next + remainder, action: 'none' };
    }

    if (data === '\r' || data === '\n') {
      return {
        value: '',
        action: 'send-stay',
        payload: value ? value + '\r' : '\r'
      };
    }

    // Other control/escape sequences are actions: send the visible text first,
    // then the action, so ordering is preserved.
    if (/[\x00-\x1f\x7f]/.test(data)) {
      if (value) {
        return {
          value: '',
          action: 'send-then-action',
          payload: value,
          actionPayload: data
        };
      }
      return { value: '', action: 'action', payload: data };
    }

    var capacity = cap - bufferLength(value);
    if (capacity <= 0) {
      return { value: value, action: 'limit' };
    }
    var fitted = truncateCodePoints(data, capacity);
    if (fitted.length < data.length) {
      return { value: value + fitted, action: 'limit' };
    }
    return { value: value + data, action: 'none' };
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
      schedule: false
    };

    if (code === 4001) {
      outcome.text = 'Another tab or device took over this session.';
      outcome.showReconnect = true;
      outcome.reconnectLabel = 'Take over';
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

  // utteranceTimeout is a stall budget, not a duration estimate. It is re-armed
  // on speech boundaries; this value only bounds a stuck engine.
  function utteranceTimeout(text, perChar, min, max) {
    var timeout = String(text || '').length * perChar;
    if (timeout < min) {
      timeout = min;
    }
    if (timeout > max) {
      timeout = max;
    }
    return timeout;
  }

  // speechResumeOffset maps a boundary event back to a character offset in the
  // utterance so an interrupted utterance can be replayed from the next word.
  // charIndex/charLength are relative to `text`; both are engine-dependent.
  function speechResumeOffset(text, charIndex, charLength) {
    var value = String(text == null ? '' : text);
    var length = value.length;
    var offset = Number(charIndex);
    if (!isFinite(offset) || offset < 0) {
      return 0;
    }
    var spoken = Number(charLength);
    if (isFinite(spoken) && spoken > 0) {
      offset += spoken;
    }
    if (offset > length) {
      offset = length;
    }
    return offset;
  }

  // isSpeechInterruption reports engine stops that are safe to replay. Chrome
  // reports cancellations as interrupted/canceled and collapses most other
  // failures into synthesis-failed.
  function isSpeechInterruption(error) {
    return error === 'interrupted' || error === 'canceled' ||
      error === 'audio-busy' || error === 'synthesis-failed';
  }

  // chooseVoice prefers a local (on-device) voice for the page language.
  // Chrome's remote voices stop mid-utterance after roughly 15 s and are the
  // common source of truncated speech. Returns null to use the browser default.
  function chooseVoice(voices, lang) {
    if (!Array.isArray(voices) || voices.length === 0) {
      return null;
    }
    var wanted = String(lang || '').toLowerCase();
    var base = wanted.split('-')[0];
    var fallback = null;
    for (var index = 0; index < voices.length; index += 1) {
      var voice = voices[index];
      if (!voice) {
        continue;
      }
      var language = String(voice.lang || '').toLowerCase();
      var matches = !base || !language || language.indexOf(base) === 0;
      if (!matches) {
        continue;
      }
      if (!fallback) {
        fallback = voice;
      }
      if (voice.localService) {
        return voice;
      }
    }
    return fallback;
  }

  RemoteDev.logic = {
    trimLastCodePoint: trimLastCodePoint,
    bufferLength: bufferLength,
    truncateCodePoints: truncateCodePoints,
    dictationJoiner: dictationJoiner,
    sanitizeTranscript: sanitizeTranscript,
    bufferCountLabel: bufferCountLabel,
    dictationAction: dictationAction,
    reduceFullBuffer: reduceFullBuffer,
    closeOutcome: closeOutcome,
    utteranceTimeout: utteranceTimeout,
    speechResumeOffset: speechResumeOffset,
    isSpeechInterruption: isSpeechInterruption,
    chooseVoice: chooseVoice
  };
})();
