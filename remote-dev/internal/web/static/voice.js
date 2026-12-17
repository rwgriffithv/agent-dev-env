(function () {
  'use strict';

  var body = document.body;
  if (!body || !body.classList.contains('terminal-body') || !window.RemoteDev) {
    return;
  }

  var speechClient = window.SpeechClient;
  var voiceText = window.RemoteDev.voiceText;
  var logic = window.RemoteDev.logic;
  var toggle = document.getElementById('voice-toggle');
  if (!toggle || !speechClient || typeof speechClient.createSpeechController !== 'function' ||
    !voiceText || typeof voiceText.SpeechStream !== 'function' ||
    typeof voiceText.chunkSpeech !== 'function') {
    // The shared client or a text helper failed to load. Do not fall back to
    // browser speech; leave Voice hidden.
    return;
  }
  toggle.hidden = false;

  var STORAGE_KEY = 'rd-voice';
  var MAX_UTTERANCE_CHARS = 200;
  var MAX_QUEUED_CHARS = 30000;
  var MAX_MESSAGE_STREAMS = 64;
  var SEND_HINT = 'say enter, send, or submit to send';

  function readPreference(key) {
    try {
      return window.localStorage.getItem(key);
    } catch (error) {
      return null;
    }
  }

  function writePreference(key, value) {
    try {
      window.localStorage.setItem(key, value);
    } catch (error) {
      // Preference is not durable in this browser; keep the session state.
    }
  }

  var debugEnabled = debugRequested() || readPreference('rd-voice-debug') === '1';

  function debugRequested() {
    try {
      if ((window.location.search || '').indexOf('voice-debug') !== -1) {
        return true;
      }
      return window.location.hash === '#voice-debug';
    } catch (error) {
      return false;
    }
  }

  // Logs carry status, counts, and error codes only; never transcript or
  // assistant text.
  function debugLog(message) {
    if (!debugEnabled) {
      return;
    }
    try {
      console.debug('[voice] ' + message);
    } catch (error) {
      // Console is unavailable.
    }
  }

  var enabled = false;
  var takeoverPaused = false;
  var starting = false;
  var controller = null;
  var status = null;
  var note = '';
  var upstreamState = '';
  var eventSource = null;
  var messages = Object.create(null);
  var promptSeen = Object.create(null);
  var textFrames = 0;
  var queue = [];
  var queuedChars = 0;
  var speaking = false;
  // Invalidates in-flight start/speak results after stop, takeover, or a
  // visibility change.
  var generation = 0;

  function updateUi() {
    toggle.setAttribute('aria-pressed', enabled ? 'true' : 'false');
    var title;
    if (takeoverPaused) {
      title = 'Voice paused: another device took over';
    } else if (!enabled) {
      title = note || 'Dictate or read replies with the self-hosted speech service; ' + SEND_HINT;
    } else if (starting) {
      title = 'Voice starting…';
    } else if (note) {
      title = note;
    } else if (status && !status.stt) {
      title = 'Voice on: reading replies; dictation is unavailable';
    } else if (status && !status.tts) {
      title = 'Voice on: dictating; reading replies is unavailable';
    } else if (upstreamState === 'waiting') {
      title = 'Voice on; waiting for the OpenCode service';
    } else {
      title = 'Voice on: each segment is sent or buffered; ' + SEND_HINT + '; tap to stop';
    }
    toggle.title = title;
    toggle.setAttribute('aria-label', title);
  }

  function showNotice(notice) {
    if (!notice || typeof notice.message !== 'string' || !notice.message) {
      return;
    }
    note = notice.message;
    debugLog('notice ' + (notice.code || 'unknown') +
      (notice.feature ? ' feature=' + notice.feature : ''));
    if (typeof window.RemoteDev.showTerminalStatus === 'function') {
      window.RemoteDev.showTerminalStatus(notice.message, true);
    }
    updateUi();
  }

  function clearSpeechQueue() {
    queue = [];
    queuedChars = 0;
  }

  function onFinal(text) {
    if (!text || typeof window.RemoteDev.sendDictation !== 'function') {
      return;
    }
    // app.js owns sanitization, punctuation, buffering, and submit routing.
    window.RemoteDev.sendDictation(text, navigator.language || 'en-US');
  }

  function onPhrase() {
    // The shared client stops playback and returns recognition to STT before
    // invoking this callback. Drop the remaining sentences so the reply does
    // not resume from the queue.
    clearSpeechQueue();
    debugLog('phrase interrupt');
    if (typeof window.RemoteDev.showTerminalStatus === 'function') {
      window.RemoteDev.showTerminalStatus('Reading stopped.');
    }
  }

  function ensureController() {
    if (controller) {
      return controller;
    }
    var headers = {};
    if (typeof body.dataset.csrf === 'string' && body.dataset.csrf) {
      headers['X-CSRF-Token'] = body.dataset.csrf;
    }
    // The BFF owns the allowlisted phrase profile. Leaving interrupt.profile empty
    // accepts the profile minted into the capability; a configured mismatch
    // disables interruption with a notice in the shared client.
    controller = speechClient.createSpeechController({
      capabilityUrl: '/api/speech/capability',
      capabilityHeaders: headers,
      stt: { enabled: true, onFinal: onFinal },
      interrupt: { duringTts: true, onPhrase: onPhrase },
      tts: { enabled: true, interrupt: true },
      onNotice: showNotice
    });
    return controller;
  }

  function resetPromptState() {
    promptSeen = Object.create(null);
    if (typeof window.RemoteDev.clearVoicePrompt === 'function') {
      window.RemoteDev.clearVoicePrompt();
    }
  }

  function openEvents() {
    if (!enabled || takeoverPaused || !status || (!status.stt && !status.tts) || eventSource) {
      return;
    }
    if (typeof window.EventSource !== 'function') {
      note = status.tts
        ? 'Reading replies is unavailable in this browser.'
        : 'Prompt-aware dictation is unavailable in this browser.';
      updateUi();
      return;
    }
    upstreamState = 'connecting';
    updateUi();
    try {
      eventSource = new window.EventSource('/api/voice/stream');
    } catch (error) {
      eventSource = null;
      upstreamState = '';
      return;
    }
    eventSource.onopen = function () {
      resetPromptState();
      messages = Object.create(null);
      upstreamState = 'open';
      updateUi();
    };
    eventSource.onerror = function () {
      // EventSource reconnects on its own; keep the mode on. Prompt state is
      // cleared because events missed while disconnected cannot be trusted.
      resetPromptState();
      upstreamState = 'waiting';
      updateUi();
    };
    eventSource.addEventListener('status', function (event) {
      try {
        var payload = JSON.parse(event.data);
        upstreamState = payload && payload.state ? payload.state : '';
      } catch (error) {
        upstreamState = '';
      }
      updateUi();
    });
    eventSource.addEventListener('text', function (event) {
      if (!enabled) {
        return;
      }
      var frame;
      try {
        frame = JSON.parse(event.data);
      } catch (error) {
        return;
      }
      onText(frame);
    });
    eventSource.addEventListener('prompt', function (event) {
      if (!enabled) {
        return;
      }
      var frame;
      try {
        frame = JSON.parse(event.data);
      } catch (error) {
        return;
      }
      onPrompt(frame);
    });
    eventSource.addEventListener('session', function () {
      if (!enabled) {
        return;
      }
      resetPromptState();
    });
    eventSource.addEventListener('replaced', function () {
      // Another client owns the stream. Close instead of reconnecting, or the
      // two clients would replace each other in a loop.
      voiceTakeover();
    });
  }

  function closeEvents() {
    if (eventSource) {
      try {
        eventSource.close();
      } catch (error) {
        // Already closed.
      }
      eventSource = null;
    }
    upstreamState = '';
    messages = Object.create(null);
    resetPromptState();
  }

  function onPrompt(frame) {
    if (!frame || typeof frame !== 'object') {
      return;
    }
    if (frame.action !== 'open' && frame.action !== 'closed') {
      return;
    }
    if (frame.kind !== 'form' && frame.kind !== 'permission') {
      return;
    }
    if (typeof frame.id !== 'string' || !frame.id ||
      typeof frame.sessionID !== 'string' || !frame.sessionID) {
      return;
    }
    // app.js owns prompt-aware dictation routing; voice.js owns deduplication
    // and speaking the prompt once through the existing speech queue.
    if (typeof window.RemoteDev.applyVoicePrompt === 'function') {
      window.RemoteDev.applyVoicePrompt(frame);
    }
    var key = frame.kind + '|' + frame.id;
    if (frame.action === 'closed') {
      delete promptSeen[key];
      return;
    }
    if (promptSeen[key]) {
      return;
    }
    promptSeen[key] = true;
    if (!status || !status.tts || !logic || typeof logic.promptSpeechText !== 'function') {
      return;
    }
    var text = logic.promptSpeechText(frame);
    if (text) {
      enqueueSpeech(text);
    }
  }

  function onText(frame) {
    if (!frame || !frame.sessionID || !frame.messageID) {
      return;
    }
    var key = frame.sessionID + '|' + frame.messageID;
    var stream = messages[key];
    if (!stream) {
      stream = new voiceText.SpeechStream(enqueueSpeech);
      messages[key] = stream;
      pruneMessages();
    }
    if (frame.event === 'delta') {
      textFrames += 1;
      if (textFrames === 1 || textFrames % 10 === 0) {
        debugLog('delta n=' + textFrames + ' ord=' + frame.ordinal +
          ' len=' + (typeof frame.delta === 'string' ? frame.delta.length : 0));
      }
      stream.delta(frame.ordinal, frame.delta);
      return;
    }
    if (frame.event === 'ended') {
      debugLog('ended ord=' + frame.ordinal + ' frames=' + textFrames);
      stream.end();
      delete messages[key];
    }
  }

  // The server drops `ended` for a session the listener has left, so a long
  // voice session can accumulate message streams. Keep the map bounded.
  function pruneMessages() {
    var keys = Object.keys(messages);
    if (keys.length <= MAX_MESSAGE_STREAMS) {
      return;
    }
    var excess = keys.length - MAX_MESSAGE_STREAMS;
    for (var index = 0; index < excess; index += 1) {
      delete messages[keys[index]];
    }
  }

  function enqueueSpeech(text) {
    var chunks = voiceText.chunkSpeech(text, MAX_UTTERANCE_CHARS);
    for (var index = 0; index < chunks.length; index += 1) {
      pushUtterance(chunks[index]);
    }
    debugLog('sentence chars=' + text.length + ' queue=' + queue.length);
    pumpSpeech();
  }

  // Bound the backlog so a fast or runaway stream cannot queue hours of stale
  // speech. Newer text is dropped once the cap is reached.
  function pushUtterance(text) {
    if (!text || queuedChars >= MAX_QUEUED_CHARS) {
      return;
    }
    queue.push(text);
    queuedChars += text.length + 1;
  }

  function pumpSpeech() {
    if (!enabled || takeoverPaused || starting || speaking || queue.length === 0) {
      return;
    }
    if (!status || !status.tts) {
      clearSpeechQueue();
      return;
    }
    var text = queue.shift();
    queuedChars -= text.length + 1;
    if (queuedChars < 0) {
      queuedChars = 0;
    }
    var current = generation;
    speaking = true;
    ensureController().speak(text).then(function () {
      if (current !== generation) {
        return;
      }
      speaking = false;
      pumpSpeech();
    }, function (error) {
      if (current !== generation) {
        return;
      }
      speaking = false;
      var code = error && error.code ? error.code : '';
      if (code === 'interrupted' || code === 'aborted') {
        // Interrupt/takeover/disable already changed the queue or mode.
        clearSpeechQueue();
      } else {
        debugLog('speak failed ' + (code || 'error'));
        showNotice({ code: code || 'tts_failed', message: 'Reading replies failed.' });
      }
      // Do not continue a partially completed reply after a transport error.
      clearSpeechQueue();
    });
  }

  function startVoice(interactive) {
    if (!enabled || takeoverPaused || starting) {
      return Promise.resolve();
    }
    starting = true;
    note = '';
    updateUi();
    var current = generation;
    debugLog('start');
    return ensureController().start().then(function (result) {
      if (current !== generation || !enabled || takeoverPaused) {
        return;
      }
      starting = false;
      status = result;
      debugLog('started speech=' + !!result.speech + ' stt=' + !!result.stt +
        ' interrupt=' + !!result.interrupt + ' tts=' + !!result.tts + ' aec=' + !!result.aec);
      if (!result.speech || (!result.stt && !result.tts)) {
        var reason = note;
        disableVoice();
        if (reason) {
          showNotice({ code: 'speech_unavailable', message: reason });
        } else if (interactive) {
          showNotice({
            code: 'speech_unavailable',
            message: 'Speech is unavailable in this browser.'
          });
        }
        return;
      }
      if (result.stt || result.tts) {
        openEvents();
      } else {
        closeEvents();
      }
      if (typeof window.RemoteDev.refreshDictationSkills === 'function') {
        window.RemoteDev.refreshDictationSkills();
      }
      updateUi();
    }).catch(function (error) {
      if (current !== generation) {
        return;
      }
      starting = false;
      var code = error && error.code ? error.code : '';
      debugLog('start failed ' + (code || 'error'));
      if (code === 'aborted') {
        return;
      }
      var reason = note;
      if (!reason && error && typeof error.message === 'string') {
        reason = error.message;
      }
      disableVoice();
      if (interactive) {
        showNotice({ code: code || 'speech_unavailable', message: reason || 'Speech could not start.' });
      }
    });
  }

  function enableVoice(interactive) {
    if (enabled) {
      return;
    }
    enabled = true;
    takeoverPaused = false;
    status = null;
    note = '';
    writePreference(STORAGE_KEY, '1');
    updateUi();
    startVoice(interactive);
  }

  function disableVoice() {
    if (!enabled) {
      return;
    }
    enabled = false;
    takeoverPaused = false;
    starting = false;
    generation += 1;
    status = null;
    note = '';
    clearSpeechQueue();
    speaking = false;
    writePreference(STORAGE_KEY, '0');
    if (controller) {
      controller.stop();
    }
    closeEvents();
    debugLog('disable');
    updateUi();
  }

  // voiceTakeover pauses this page when another client owns the terminal or
  // the server replaced its voice stream. The preference stays on so
  // voiceResume can restore it after the user takes the terminal back.
  function voiceTakeover() {
    if (!enabled || takeoverPaused) {
      return;
    }
    takeoverPaused = true;
    starting = false;
    generation += 1;
    clearSpeechQueue();
    speaking = false;
    if (controller) {
      controller.stop();
    }
    closeEvents();
    updateUi();
  }

  function voiceResume() {
    if (!takeoverPaused) {
      return;
    }
    takeoverPaused = false;
    updateUi();
    if (enabled) {
      startVoice(false);
    }
  }

  toggle.addEventListener('click', function () {
    if (enabled) {
      disableVoice();
    } else {
      enableVoice(true);
    }
    // The buffer is a display mirror; keep the terminal focused so typed and
    // Backspace corrections reach it immediately after toggling Voice.
    if (window.RemoteDev.term && typeof window.RemoteDev.term.focus === 'function') {
      window.RemoteDev.term.focus();
    }
  });

  // Stop capture and playback while the page is hidden; restart on return.
  // This avoids holding the microphone in a background tab and starts from a
  // fresh capability mint after a mobile background/foreground cycle.
  document.addEventListener('visibilitychange', function () {
    if (document.hidden) {
      if (!enabled) {
        return;
      }
      starting = false;
      generation += 1;
      clearSpeechQueue();
      speaking = false;
      if (controller) {
        controller.stop();
      }
      closeEvents();
      updateUi();
      return;
    }
    if (enabled && !takeoverPaused) {
      startVoice(false);
    }
  });

  window.RemoteDev.voiceTakeover = voiceTakeover;
  window.RemoteDev.voiceResume = voiceResume;

  debugLog('init shared-client=' + (typeof speechClient.version === 'string' ? speechClient.version : '?') +
    ' debug=' + debugEnabled);
  updateUi();
  if (readPreference(STORAGE_KEY) === '1') {
    // Restore the user's choice. Chrome may refuse the microphone without a
    // gesture; the start failure path turns Voice off cleanly.
    enableVoice(false);
  }
})();
