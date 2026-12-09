(function () {
  'use strict';

  var body = document.body;
  if (!body || !body.classList.contains('terminal-body') || !window.RemoteDev) {
    return;
  }

  var SpeechRecognition = window.SpeechRecognition || window.webkitSpeechRecognition;
  var canSpeak = typeof window.speechSynthesis !== 'undefined' &&
    typeof window.SpeechSynthesisUtterance !== 'undefined';
  var voiceText = window.RemoteDev.voiceText;
  var clientLogic = window.RemoteDev.logic;
  if (canSpeak && (!voiceText || typeof voiceText.SpeechStream !== 'function')) {
    // The speech text module failed to load; keep dictation but do not start
    // a TTS stream the client cannot turn into utterances.
    canSpeak = false;
  }
  if (canSpeak && (!clientLogic || typeof clientLogic.utteranceTimeout !== 'function')) {
    canSpeak = false;
  }
  if (!SpeechRecognition && !canSpeak) {
    return;
  }

  var toggle = document.getElementById('voice-toggle');
  if (!toggle) {
    return;
  }
  toggle.hidden = false;

  var STORAGE_KEY = 'rd-voice';
  var NOTICE_KEY = 'rd-voice-notice';
  var MAX_UTTERANCE_CHARS = 200;
  var MAX_QUEUED_CHARS = 30000;
  // The timer is a stall budget, re-armed on word boundaries. The fallback is
  // deliberately generous: the previous 90 ms/char, 5 s minimum cut normal
  // speech off after roughly a dozen words.
  var MIN_UTTERANCE_TIMEOUT = 15000;
  var MAX_UTTERANCE_TIMEOUT = 120000;
  var UTTERANCE_MS_PER_CHAR = 250;
  var MAX_MESSAGE_STREAMS = 64;

  // Storage is best-effort: private modes and policy can throw, and the
  // toggle must still be reachable.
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

  var enabled = false;
  var userEnabled = false;
  var wantListening = false;
  var listening = false;
  var pausedForSpeech = false;
  var restartTimer = 0;
  var recognition = null;
  var eventSource = null;
  var upstreamState = '';
  var queue = [];
  var queuedChars = 0;
  var speaking = false;
  var speechTimer = 0;
  var speechGeneration = 0;
  var messages = Object.create(null);

  function updateUi() {
    toggle.setAttribute('aria-pressed', enabled ? 'true' : 'false');
    var title = 'Dictate into the terminal and read OpenCode replies';
    if (enabled) {
      if (!SpeechRecognition) {
        title = 'Reading OpenCode replies; dictation is unavailable in this browser';
      } else if (canSpeak && upstreamState === 'waiting') {
        title = 'Voice on; waiting for the OpenCode service';
      } else {
        title = 'Voice on: dictate, or tap to stop';
      }
    }
    toggle.title = title;
  }

  function enableVoice(userGesture) {
    if (enabled) {
      return true;
    }
    if (userGesture && !readPreference(NOTICE_KEY)) {
      if (!window.confirm('Speech recognition may send audio to your browser vendor. Enable voice?')) {
        return false;
      }
      writePreference(NOTICE_KEY, '1');
    }
    enabled = true;
    userEnabled = userGesture;
    writePreference(STORAGE_KEY, '1');
    updateUi();
    if (canSpeak) {
      openEvents();
    }
    startListening();
    return true;
  }

  function disableVoice() {
    if (!enabled) {
      return;
    }
    enabled = false;
    writePreference(STORAGE_KEY, '0');
    stopListening();
    cancelSpeech();
    closeEvents();
    updateUi();
  }

  toggle.addEventListener('click', function () {
    if (enabled) {
      disableVoice();
    } else {
      enableVoice(true);
    }
  });

  function ensureRecognition() {
    if (recognition || !SpeechRecognition) {
      return recognition;
    }
    recognition = new SpeechRecognition();
    recognition.continuous = true;
    recognition.interimResults = true;
    recognition.lang = navigator.language || 'en-US';

    recognition.onstart = function () {
      listening = true;
    };

    recognition.onresult = function (event) {
      for (var index = event.resultIndex; index < event.results.length; index += 1) {
        var result = event.results[index];
        if (!result.isFinal) {
          continue;
        }
        // Ignore final results while the speaker is playing so the mic does
        // not transcribe the TTS output back into the terminal.
        if (speaking || queue.length > 0) {
          continue;
        }
        var transcript = result[0] && result[0].transcript ? result[0].transcript.trim() : '';
        if (transcript) {
          // Route dictation through the shared input path so it is coalesced
          // like typing and, in full-buffer mode, lands in the visible box
          // instead of submitting behind the user's back.
          window.RemoteDev.sendInput(transcript);
          window.RemoteDev.sendInput('\r');
        }
      }
    };

    // The microphone is paused while TTS is speaking (see pumpSpeech). That
    // keeps speaker output from being transcribed back into the terminal and
    // from firing barge-in that would cancel the assistant mid-sentence.

    recognition.onerror = function (event) {
      var fatal = event.error === 'not-allowed' || event.error === 'service-not-allowed' ||
        event.error === 'audio-capture' || event.error === 'network' ||
        event.error === 'language-not-supported';
      if (!fatal) {
        return;
      }
      var message = 'Speech recognition is unavailable in this browser.';
      if (event.error === 'not-allowed' || event.error === 'service-not-allowed') {
        message = 'Microphone permission was denied. Enable it in your browser settings to dictate.';
      } else if (event.error === 'network') {
        message = 'Speech recognition needs a network connection in this browser.';
      }
      disableVoice();
      if (userEnabled) {
        window.alert(message);
      }
    };

    recognition.onend = function () {
      listening = false;
      if (!enabled || !wantListening || document.hidden || pausedForSpeech) {
        return;
      }
      scheduleRestart();
    };

    return recognition;
  }

  function startListening() {
    if (!SpeechRecognition || !enabled || pausedForSpeech) {
      return;
    }
    wantListening = true;
    if (document.hidden || listening) {
      return;
    }
    ensureRecognition();
    try {
      recognition.start();
      listening = true;
    } catch (error) {
      listening = false;
      // A refused start usually means no user gesture or a permission
      // problem; fall back to off rather than showing a pressed button that
      // does nothing.
      if (error && error.name === 'NotAllowedError') {
        disableVoice();
        if (userEnabled) {
          window.alert('Microphone permission was denied. Enable it in your browser settings to dictate.');
        }
      }
    }
  }

  function stopListening() {
    wantListening = false;
    if (restartTimer) {
      window.clearTimeout(restartTimer);
      restartTimer = 0;
    }
    if (recognition && listening) {
      try {
        recognition.stop();
      } catch (error) {
        // Already stopped.
      }
    }
    listening = false;
  }

  // Pause recognition while TTS is speaking so the speaker output cannot echo
  // back into the mic or cancel playback. resumeListeningAfterSpeech restores
  // the user's listening preference once the queue drains.
  function pauseListeningForSpeech() {
    if (!SpeechRecognition) {
      return;
    }
    pausedForSpeech = true;
    if (restartTimer) {
      window.clearTimeout(restartTimer);
      restartTimer = 0;
    }
    if (recognition && listening) {
      try {
        recognition.stop();
      } catch (error) {
        // Already stopped.
      }
    }
    listening = false;
  }

  function resumeListeningAfterSpeech() {
    if (!pausedForSpeech) {
      return;
    }
    pausedForSpeech = false;
    if (enabled && wantListening && !document.hidden) {
      startListening();
    }
  }

  function scheduleRestart() {
    if (restartTimer) {
      return;
    }
    restartTimer = window.setTimeout(function () {
      restartTimer = 0;
      if (enabled && wantListening && !listening && !document.hidden) {
        startListening();
      }
    }, 300);
  }

  // Chrome ends continuous recognition on silence; resume only while the mode
  // is on and the page is visible. Mic access is not requested while hidden.
  document.addEventListener('visibilitychange', function () {
    if (document.hidden) {
      stopListening();
    } else if (enabled) {
      startListening();
    }
  });

  function openEvents() {
    if (!canSpeak || eventSource) {
      return;
    }
    upstreamState = 'connecting';
    updateUi();
    try {
      eventSource = new EventSource('/api/voice/stream');
    } catch (error) {
      eventSource = null;
      return;
    }
    eventSource.onopen = function () {
      // New stream, new text. Drop any partial message buffers from before a
      // reconnect so stale deltas cannot be spliced together.
      messages = Object.create(null);
    };
    eventSource.onerror = function () {
      // EventSource reconnects on its own; keep the mode on.
      upstreamState = 'waiting';
      updateUi();
    };
    eventSource.addEventListener('status', function (event) {
      try {
        var status = JSON.parse(event.data);
        upstreamState = status && status.state ? status.state : '';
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
    updateUi();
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
      stream.delta(frame.ordinal, frame.delta);
      return;
    }

    if (frame.event === 'ended') {
      // Only flush the tail. ended.text is intentionally not spoken: it would
      // replay text emitted before voice was enabled.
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
    if (!canSpeak || !enabled || speaking || queue.length === 0) {
      return;
    }
    var text = queue.shift();
    queuedChars -= text.length + 1;
    if (queuedChars < 0) {
      queuedChars = 0;
    }
    // Each utterance gets its own generation so a late boundary/error event
    // from a finished utterance cannot re-arm or finish the next one.
    speechGeneration += 1;
    var generation = speechGeneration;
    var utterance = new SpeechSynthesisUtterance(text);
    utterance.lang = navigator.language || 'en-US';
    speaking = true;
    pauseListeningForSpeech();
    armSpeechTimer(generation, text);
    // Re-arm on each word so the watchdog measures a stall, not the total
    // duration. Engines that never emit onboundary keep the generous fallback.
    utterance.onboundary = function () {
      if (generation === speechGeneration) {
        armSpeechTimer(generation, text);
      }
    };
    utterance.onend = function () {
      finishUtterance(generation);
    };
    utterance.onerror = function () {
      finishUtterance(generation);
    };
    try {
      window.speechSynthesis.speak(utterance);
    } catch (error) {
      finishUtterance(generation);
    }
  }

  function finishUtterance(generation) {
    if (generation !== speechGeneration) {
      return;
    }
    // Invalidate late events from this utterance before starting the next.
    speechGeneration += 1;
    clearSpeechTimer();
    speaking = false;
    pumpSpeech();
    if (!speaking) {
      resumeListeningAfterSpeech();
    }
  }

  // Some browsers never fire onend for an interrupted or backgrounded
  // utterance. Recover after a bounded stall so the queue and dictation do not
  // wedge behind it.
  function recoverUtterance(generation) {
    if (generation !== speechGeneration) {
      return;
    }
    speechGeneration += 1;
    clearSpeechTimer();
    speaking = false;
    if (canSpeak) {
      try {
        window.speechSynthesis.cancel();
      } catch (error) {
        // Already cancelled.
      }
    }
    pumpSpeech();
    if (!speaking) {
      resumeListeningAfterSpeech();
    }
  }

  function armSpeechTimer(generation, text) {
    clearSpeechTimer();
    speechTimer = window.setTimeout(function () {
      recoverUtterance(generation);
    }, utteranceTimeout(text));
  }

  function utteranceTimeout(text) {
    return clientLogic.utteranceTimeout(
      text,
      UTTERANCE_MS_PER_CHAR,
      MIN_UTTERANCE_TIMEOUT,
      MAX_UTTERANCE_TIMEOUT
    );
  }

  function clearSpeechTimer() {
    if (speechTimer) {
      window.clearTimeout(speechTimer);
      speechTimer = 0;
    }
  }

  function cancelSpeech() {
    speechGeneration += 1;
    clearSpeechTimer();
    queue = [];
    queuedChars = 0;
    speaking = false;
    if (canSpeak) {
      try {
        window.speechSynthesis.cancel();
      } catch (error) {
        // Already cancelled.
      }
    }
    resumeListeningAfterSpeech();
  }

  updateUi();
  if (readPreference(STORAGE_KEY) === '1') {
    // Restore the user's choice. The browser may refuse to start the mic
    // without a gesture; that path turns the mode off cleanly.
    enableVoice(false);
  }
})();
