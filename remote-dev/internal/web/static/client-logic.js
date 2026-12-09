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

  // reduceFullBuffer applies one xterm input chunk to the visible full-buffer
  // value. Actions:
  //   none             update the box only
  //   send             send payload, then show value (usually empty)
  //   send-exit        send payload, show value, leave full-buffer mode
  //   send-then-action send payload, then actionPayload, show value
  //   action           send payload as an action, leave the box unchanged
  function reduceFullBuffer(value, data, maxChars) {
    value = value || '';
    data = data || '';
    if (!data) {
      return { value: value, action: 'none' };
    }

    // IME mirror and backspace arrive as one or more \u007f followed by
    // replacement text. Apply them to the box, not the PTY.
    var erase = 0;
    while (erase < data.length && data.charAt(erase) === '\u007f') {
      erase += 1;
    }
    if (erase > 0) {
      var next = value;
      for (var index = 0; index < erase; index += 1) {
        next = trimLastCodePoint(next);
      }
      return {
        value: next + data.substring(erase),
        action: 'none'
      };
    }

    if (data === '\r' || data === '\n') {
      return {
        value: '',
        action: 'send-exit',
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

    var appended = value + data;
    if (appended.length >= maxChars) {
      return { value: '', action: 'send', payload: appended };
    }
    return { value: appended, action: 'none' };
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
    reduceFullBuffer: reduceFullBuffer,
    closeOutcome: closeOutcome,
    utteranceTimeout: utteranceTimeout,
    speechResumeOffset: speechResumeOffset,
    isSpeechInterruption: isSpeechInterruption,
    chooseVoice: chooseVoice
  };
})();
