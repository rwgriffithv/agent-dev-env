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
  if (canSpeak && (!clientLogic || typeof clientLogic.utteranceTimeout !== 'function' ||
    typeof clientLogic.speechResumeOffset !== 'function' ||
    typeof clientLogic.isSpeechInterruption !== 'function' ||
    typeof clientLogic.chooseVoice !== 'function')) {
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
  // Chrome on Android mutes or truncates synthesis that starts while the
  // microphone session is still closing. Wait for recognition.onend, then let
  // the audio route settle before speaking.
  var RECOGNITION_STOP_FALLBACK_MS = 400;
  var SPEECH_SETTLE_MS = 120;
  // Do not restart the mic in the short gaps between streamed sentences.
  var RESUME_GRACE_MS = 1500;
  // Bound replays of an interrupted utterance so a broken engine cannot loop.
  var MAX_SPEECH_REPLAYS = 4;

  // Storage is best-effort: private modes and policy can throw, and the
  // toggle must still be reachable.
  function readPreference(key) {
    try {
      return window.localStorage.getItem(key);
    } catch (error) {
      return null;
    }
  }

  var debugEnabled = readPreference('rd-voice-debug') === '1' || debugRequested();
  var debugPanel = null;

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

  // Debug logs carry lengths, voice names, and error codes only, never
  // transcript or assistant text. Enable with `?voice-debug=1` (also renders
  // an on-screen panel, usable on a phone) or localStorage[rd-voice-debug]=1.
  function debugLog(message) {
    if (!debugEnabled) {
      return;
    }
    var line = new Date().toISOString().slice(11, 23) + ' ' + message;
    try {
      console.debug('[voice] ' + line);
    } catch (error) {
      // Console is unavailable; the panel still works.
    }
    var panel = ensureDebugPanel();
    if (!panel) {
      return;
    }
    var entry = document.createElement('div');
    entry.textContent = line;
    panel.body.appendChild(entry);
    while (panel.body.childNodes.length > 200) {
      panel.body.removeChild(panel.body.firstChild);
    }
    panel.body.scrollTop = panel.body.scrollHeight;
  }

  function ensureDebugPanel() {
    if (debugPanel) {
      return debugPanel;
    }
    if (!document.body) {
      return null;
    }
    var wrap = document.createElement('div');
    wrap.style.cssText = 'position:fixed;left:0;right:0;bottom:0;z-index:2147483647;' +
      'max-height:40vh;overflow:auto;background:rgba(0,0,0,.88);color:#9f9;' +
      'font:10px/1.35 ui-monospace,SFMono-Regular,Menlo,monospace;padding:4px 6px;' +
      'white-space:pre-wrap;';
    var head = document.createElement('div');
    head.style.cssText = 'display:flex;justify-content:space-between;gap:8px;color:#ddd;';
    var title = document.createElement('span');
    title.textContent = 'Voice debug';
    var close = document.createElement('button');
    close.type = 'button';
    close.textContent = '\u00d7';
    close.style.cssText = 'background:transparent;color:#ddd;border:1px solid #666;' +
      'border-radius:3px;font:inherit;padding:0 6px;';
    close.addEventListener('click', function () {
      wrap.remove();
      debugPanel = null;
    });
    head.appendChild(title);
    head.appendChild(close);
    var body = document.createElement('div');
    wrap.appendChild(head);
    wrap.appendChild(body);
    document.body.appendChild(wrap);
    debugPanel = { wrap: wrap, body: body };
    return debugPanel;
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
  var recognitionFailed = false;
  var dictationNote = '';
  var restartTimer = 0;
  var recognition = null;
  var eventSource = null;
  var upstreamState = '';
  var queue = [];
  var queuedChars = 0;
  var speaking = false;
  var speechTimer = 0;
  var speechStartTimer = 0;
  var resumeTimer = 0;
  var pendingSpeechStart = null;
  var utteranceFullText = '';
  var utteranceOffset = 0;
  var utteranceBoundaries = 0;
  var speechReplays = 0;
  var speechGeneration = 0;
  var messages = Object.create(null);
  var textFrames = 0;
  var preferredVoice = null;
  var voiceResolutionTimer = 0;
  var voiceResolutionAttempts = 0;
  var takeoverPaused = false;

  // Shared title hint. The Buffer toggle owns the buffering explanation; this
  // only names the words that submit.
  var SEND_HINT = 'say enter, send, or submit to send';

  function updateUi() {
    toggle.setAttribute('aria-pressed', enabled ? 'true' : 'false');
    var title = canSpeak && preferredVoice
      ? 'Dictate or read replies with an on-device voice; ' + SEND_HINT
      : 'Dictate into the terminal; ' + SEND_HINT;
    if (enabled) {
      if (takeoverPaused) {
        title = 'Voice paused: another device took over';
      } else if (!SpeechRecognition || recognitionFailed) {
        title = canSpeak && preferredVoice
          ? 'Reading OpenCode replies; ' +
            (dictationNote || 'dictation is unavailable in this browser')
          : (dictationNote || 'Voice is on');
      } else if (!canSpeak) {
        title = 'Voice on: dictating; ' + SEND_HINT;
      } else if (!preferredVoice) {
        title = 'Voice on: dictating; reading needs an on-device voice';
      } else if (upstreamState === 'waiting') {
        title = 'Voice on; waiting for the OpenCode service';
      } else {
        title = 'Voice on: each segment is sent or buffered; ' + SEND_HINT +
          '; tap to stop';
      }
    }
    toggle.title = title;
    toggle.setAttribute('aria-label', title);
  }

  // resolveVoice decides whether an on-device voice exists for the page
  // language. It is a tri-state: true with preferredVoice means TTS is ready,
  // true with null means no local voice (keep dictation, disable TTS), and
  // false means getVoices() is still empty and the caller should retry.
  function resolveVoice() {
    if (!canSpeak || !window.speechSynthesis ||
      typeof window.speechSynthesis.getVoices !== 'function') {
      return true;
    }
    var voices = window.speechSynthesis.getVoices();
    if (!voices || voices.length === 0) {
      return false;
    }
    var voice = clientLogic.chooseVoice(voices, navigator.language || 'en-US');
    preferredVoice = voice;
    debugLog('voice=' + (voice ? voice.name : 'none local') +
      ' local=' + (voice ? voice.localService : 'n/a') +
      ' count=' + voices.length);
    if (!voice) {
      // Never fall back to a remote voice. Stop the relay and any queued
      // speech; dictation stays available and the UI explains the limit.
      if (eventSource) {
        closeEvents();
      }
      cancelSpeech();
    } else if (enabled && !takeoverPaused && !eventSource) {
      openEvents();
    }
    updateUi();
    return true;
  }

  function scheduleVoiceResolution() {
    if (!canSpeak || voiceResolutionTimer || voiceResolutionAttempts >= 20) {
      return;
    }
    voiceResolutionAttempts += 1;
    voiceResolutionTimer = window.setTimeout(function () {
      voiceResolutionTimer = 0;
      if (!resolveVoice()) {
        scheduleVoiceResolution();
      }
    }, 250);
  }

  function enableVoice(userGesture) {
    if (enabled) {
      return true;
    }
    if (userGesture && !readPreference(NOTICE_KEY)) {
      var notice = 'Reading replies uses only an on-device voice. Enable voice?';
      if (SpeechRecognition) {
        notice = 'Speech recognition may send audio to your browser vendor. ' + notice;
      }
      if (!window.confirm(notice)) {
        return false;
      }
      writePreference(NOTICE_KEY, '1');
    }
    enabled = true;
    userEnabled = userGesture;
    takeoverPaused = false;
    writePreference(STORAGE_KEY, '1');
    updateUi();
    debugLog('enable stt=' + !!SpeechRecognition + ' tts=' + canSpeak +
      ' android=' + /Android/i.test(navigator.userAgent || ''));
    if (canSpeak && !resolveVoice()) {
      scheduleVoiceResolution();
    }
    startListening();
    if (typeof window.RemoteDev.refreshDictationSkills === 'function') {
      window.RemoteDev.refreshDictationSkills();
    }
    return true;
  }

  function disableVoice() {
    if (!enabled) {
      return;
    }
    enabled = false;
    takeoverPaused = false;
    writePreference(STORAGE_KEY, '0');
    stopListening();
    cancelSpeech();
    closeEvents();
    // Allow a later enable to retry after a transient recognition failure.
    recognitionFailed = false;
    dictationNote = '';
    debugLog('disable');
    updateUi();
  }

  // voiceTakeover pauses this page when another client owns the terminal or
  // the server replaced its voice stream. The preference stays enabled so
  // voiceResume can restore it after the user takes the terminal back.
  function voiceTakeover() {
    if (!enabled || takeoverPaused) {
      return;
    }
    takeoverPaused = true;
    stopListening();
    cancelSpeech();
    closeEvents();
  }

  function voiceResume() {
    if (!takeoverPaused) {
      return;
    }
    takeoverPaused = false;
    updateUi();
    if (!enabled) {
      return;
    }
    startListening();
    if (!canSpeak) {
      return;
    }
    if (!preferredVoice) {
      if (!resolveVoice()) {
        scheduleVoiceResolution();
      }
      return;
    }
    openEvents();
  }

  toggle.addEventListener('click', function () {
    var changed;
    if (enabled) {
      disableVoice();
      changed = true;
    } else {
      changed = enableVoice(true);
    }
    // The buffer is a display mirror; keep the terminal focused so typed and
    // Backspace corrections reach it immediately after toggling Voice.
    if (changed && window.RemoteDev.term &&
      typeof window.RemoteDev.term.focus === 'function') {
      window.RemoteDev.term.focus();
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
        // not transcribe the TTS output back into the terminal. Recognition is
        // paused before playback; this covers late results from the abort.
        if (speaking || queue.length > 0) {
          continue;
        }
        var transcript = result[0] && result[0].transcript ? result[0].transcript.trim() : '';
        if (transcript && typeof window.RemoteDev.sendDictation === 'function') {
          // app.js owns the buffer state, sanitization, and punctuation; pass
          // the recognition language so English-only spoken commands work.
          window.RemoteDev.sendDictation(transcript, recognition.lang);
        }
      }
    };

    // The microphone is paused while TTS is speaking (see pumpSpeech). That
    // keeps speaker output from being transcribed back into the terminal and
    // from firing barge-in that would cancel the assistant mid-sentence.

    recognition.onerror = function (event) {
      var error = event && event.error ? event.error : '';
      var fatal = error === 'not-allowed' || error === 'service-not-allowed' ||
        error === 'audio-capture' || error === 'network' ||
        error === 'language-not-supported';
      if (!fatal) {
        debugLog('recognition error ' + (error || '(none)'));
        return;
      }
      var message = 'dictation is unavailable in this browser';
      if (error === 'not-allowed' || error === 'service-not-allowed') {
        message = 'dictation needs microphone permission';
      } else if (error === 'network') {
        message = 'dictation needs a speech service this browser blocks';
      }
      failDictation(message);
    };

    recognition.onend = function () {
      listening = false;
      if (pendingSpeechStart && enabled) {
        // The microphone session is closed; start the queued utterance now.
        startPendingSpeech();
        return;
      }
      if (!enabled || !wantListening || document.hidden || pausedForSpeech) {
        return;
      }
      scheduleRestart();
    };

    return recognition;
  }

  function startListening() {
    if (!SpeechRecognition || !enabled || takeoverPaused || pausedForSpeech || recognitionFailed) {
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
      debugLog('recognition start');
    } catch (error) {
      // InvalidStateError means the engine is still running even though a
      // previous stop() reported otherwise; keep the flag truthful.
      if (error && error.name === 'InvalidStateError') {
        listening = true;
        return;
      }
      listening = false;
      if (error && error.name === 'NotAllowedError') {
        failDictation('dictation needs microphone permission');
        return;
      }
      debugLog('recognition start failed ' + (error && error.name ? error.name : 'error'));
    }
  }

  // failDictation keeps the Voice mode (and therefore TTS) on when only speech
  // recognition is unavailable, e.g. Brave blocks the recognition service.
  function failDictation(message) {
    if (!canSpeak) {
      disableVoice();
      if (userEnabled) {
        window.alert(message);
      }
      return;
    }
    recognitionFailed = true;
    dictationNote = message;
    wantListening = false;
    stopListening();
    debugLog('dictation off: ' + message);
    updateUi();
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
  // the user's listening preference once the queue drains. abort() is used
  // instead of stop(): on Chrome Android stop() may wait for a final result and
  // keeps the microphone session (and audio focus) alive, which mutes the
  // speech that starts next. Returns true when a stop was actually requested.
  function pauseListeningForSpeech() {
    if (!SpeechRecognition) {
      return false;
    }
    pausedForSpeech = true;
    clearResumeTimer();
    if (restartTimer) {
      window.clearTimeout(restartTimer);
      restartTimer = 0;
    }
    var stopping = !!(recognition && listening);
    if (stopping) {
      try {
        if (typeof recognition.abort === 'function') {
          recognition.abort();
        } else {
          recognition.stop();
        }
      } catch (error) {
        // Already stopped.
      }
    }
    listening = false;
    return stopping;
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
    if (!canSpeak || !preferredVoice || eventSource || takeoverPaused) {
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
      debugLog('stream open');
    };
    eventSource.onerror = function () {
      // EventSource reconnects on its own; keep the mode on.
      upstreamState = 'waiting';
      debugLog('stream error');
      updateUi();
    };
    eventSource.addEventListener('status', function (event) {
      try {
        var status = JSON.parse(event.data);
        upstreamState = status && status.state ? status.state : '';
      } catch (error) {
        upstreamState = '';
      }
      debugLog('stream status=' + (upstreamState || 'unknown'));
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
    eventSource.addEventListener('replaced', function () {
      // The server replaced this stream because another client took over.
      // Close without reconnecting; otherwise EventSource would replace the
      // new client's stream and start a takeover loop.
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
      textFrames += 1;
      if (textFrames === 1 || textFrames % 10 === 0) {
        debugLog('delta n=' + textFrames + ' ord=' + frame.ordinal +
          ' len=' + (typeof frame.delta === 'string' ? frame.delta.length : 0));
      }
      stream.delta(frame.ordinal, frame.delta);
      return;
    }

    if (frame.event === 'ended') {
      // Only flush the tail. ended.text is intentionally not spoken: it would
      // replay text emitted before voice was enabled.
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
    if (!canSpeak || !enabled || takeoverPaused || speaking || queue.length === 0) {
      return;
    }
    if (!preferredVoice) {
      // No on-device voice: drop the backlog instead of speaking through a
      // remote fallback.
      queue = [];
      queuedChars = 0;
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
    utteranceFullText = text;
    utteranceOffset = 0;
    utteranceBoundaries = 0;
    speechReplays = 0;
    speaking = true;
    clearResumeTimer();
    var stopping = pauseListeningForSpeech();
    var utterance = buildUtterance(text, generation, 0);
    pendingSpeechStart = function () {
      beginSpeech(generation, utterance);
    };
    if (stopping) {
      // recognition.onend starts the utterance when the microphone closes.
      // The fallback covers engines that do not fire onend after abort().
      clearSpeechStartTimer();
      speechStartTimer = window.setTimeout(function () {
        speechStartTimer = 0;
        startPendingSpeech();
      }, RECOGNITION_STOP_FALLBACK_MS);
    } else {
      startPendingSpeech();
    }
  }

  // startPendingSpeech runs the queued start after a short settle delay so
  // Android has released the recording audio route before TTS begins.
  function startPendingSpeech() {
    var start = pendingSpeechStart;
    if (!start) {
      return;
    }
    pendingSpeechStart = null;
    clearSpeechStartTimer();
    window.setTimeout(function () {
      if (speaking) {
        start();
      }
    }, SPEECH_SETTLE_MS);
  }

  function buildUtterance(spoken, generation, base) {
    var utterance = new SpeechSynthesisUtterance(spoken);
    utterance.lang = navigator.language || 'en-US';
    var voice = pickVoice();
    if (voice) {
      utterance.voice = voice;
    }
    utterance.onstart = function () {
      if (generation === speechGeneration) {
        debugLog('start chars=' + spoken.length + ' synth=' + synthState());
      }
    };
    // Re-arm on each word so the watchdog measures a stall, not the total
    // duration. Engines that never emit onboundary keep the generous fallback.
    utterance.onboundary = function (event) {
      if (generation === speechGeneration) {
        utteranceBoundaries += 1;
        utteranceOffset = base + clientLogic.speechResumeOffset(
          spoken,
          event && event.charIndex,
          event && event.charLength
        );
        if (utteranceBoundaries === 1 || utteranceBoundaries % 20 === 0) {
          debugLog('boundary n=' + utteranceBoundaries + ' offset=' + utteranceOffset);
        }
        armSpeechTimer(generation, spoken);
      }
    };
    utterance.onend = function () {
      if (generation === speechGeneration) {
        debugLog('end boundaries=' + utteranceBoundaries + ' offset=' +
          utteranceOffset + '/' + utteranceFullText.length + ' synth=' + synthState());
      }
      finishUtterance(generation);
    };
    utterance.onerror = function (event) {
      onSpeechError(event, generation, spoken, base);
    };
    return utterance;
  }

  function synthState() {
    var synth = window.speechSynthesis;
    if (!synth) {
      return 'none';
    }
    return 'speaking=' + synth.speaking + ' pending=' + synth.pending +
      ' paused=' + synth.paused;
  }

  // pickVoice returns the resolved on-device voice. resolveVoice() owns the
  // decision; null means TTS is unavailable and no utterance may be spoken.
  function pickVoice() {
    return preferredVoice;
  }

  function beginSpeech(generation, utterance) {
    if (generation !== speechGeneration || !speaking) {
      return;
    }
    if (!preferredVoice) {
      // The on-device voice disappeared between queueing and playback.
      finishUtterance(generation);
      return;
    }
    clearSpeechTimer();
    armSpeechTimer(generation, utteranceFullText);
    debugLog('speak chars=' + utteranceFullText.length + ' replays=' + speechReplays);
    try {
      window.speechSynthesis.speak(utterance);
    } catch (error) {
      finishUtterance(generation);
    }
  }

  // onSpeechError replays the unspoken tail after an engine interruption.
  // Chrome reports interruptions as interrupted/canceled and collapses other
  // failures into synthesis-failed; treating those as completion is what cut
  // long replies off after the first few words.
  function onSpeechError(event, generation, spoken, base) {
    if (generation !== speechGeneration) {
      return;
    }
    var error = event && event.error ? event.error : '';
    var progressed = utteranceOffset > base;
    if (!clientLogic.isSpeechInterruption(error) ||
      speechReplays >= MAX_SPEECH_REPLAYS ||
      (!progressed && speechReplays >= 1)) {
      debugLog('speech stopped error=' + (error || '(none)') +
        ' offset=' + utteranceOffset + '/' + utteranceFullText.length +
        ' speaking=' + (window.speechSynthesis ? window.speechSynthesis.speaking : 'n/a'));
      finishUtterance(generation);
      return;
    }
    var offset = progressed ? utteranceOffset : base;
    var remainder = utteranceFullText.slice(offset);
    if (!remainder) {
      finishUtterance(generation);
      return;
    }
    speechReplays += 1;
    debugLog('speech ' + error + ' offset=' + offset + '/' +
      utteranceFullText.length + ' replay=' + speechReplays);
    clearSpeechTimer();
    // Speak after the error handler returns; the engine has already stopped.
    window.setTimeout(function () {
      if (generation !== speechGeneration || !speaking) {
        return;
      }
      beginSpeech(generation, buildUtterance(remainder, generation, offset));
    }, SPEECH_SETTLE_MS);
  }

  function finishUtterance(generation) {
    if (generation !== speechGeneration) {
      return;
    }
    // Invalidate late events from this utterance before starting the next.
    speechGeneration += 1;
    clearSpeechTimer();
    clearSpeechStartTimer();
    pendingSpeechStart = null;
    speaking = false;
    pumpSpeech();
    if (!speaking) {
      scheduleResumeListening();
    }
  }

  // Some browsers never fire onend for an interrupted or backgrounded
  // utterance. Recover after a bounded stall so the queue and dictation do not
  // wedge behind it.
  function recoverUtterance(generation) {
    if (generation !== speechGeneration) {
      return;
    }
    debugLog('speech watchdog chars=' + utteranceFullText.length);
    speechGeneration += 1;
    clearSpeechTimer();
    clearSpeechStartTimer();
    pendingSpeechStart = null;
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
      scheduleResumeListening();
    }
  }

  // scheduleResumeListening holds the microphone off through the short gaps
  // between streamed sentences; restarting it per sentence mutes TTS on
  // Android and produces churn in the recognition service.
  function scheduleResumeListening() {
    if (!pausedForSpeech || resumeTimer) {
      return;
    }
    resumeTimer = window.setTimeout(function () {
      resumeTimer = 0;
      if (speaking || queue.length > 0) {
        return;
      }
      resumeListeningAfterSpeech();
    }, RESUME_GRACE_MS);
  }

  function clearResumeTimer() {
    if (resumeTimer) {
      window.clearTimeout(resumeTimer);
      resumeTimer = 0;
    }
  }

  function clearSpeechStartTimer() {
    if (speechStartTimer) {
      window.clearTimeout(speechStartTimer);
      speechStartTimer = 0;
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
    clearSpeechStartTimer();
    clearResumeTimer();
    pendingSpeechStart = null;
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

  window.RemoteDev.voiceTakeover = voiceTakeover;
  window.RemoteDev.voiceResume = voiceResume;

  if (canSpeak && window.speechSynthesis &&
    typeof window.speechSynthesis.addEventListener === 'function') {
    window.speechSynthesis.addEventListener('voiceschanged', function () {
      voiceResolutionAttempts = 0;
      if (voiceResolutionTimer) {
        window.clearTimeout(voiceResolutionTimer);
        voiceResolutionTimer = 0;
      }
      debugLog('voices changed');
      if (!resolveVoice()) {
        scheduleVoiceResolution();
      }
    });
  }

  debugLog('init stt=' + !!SpeechRecognition + ' tts=' + canSpeak +
    ' android=' + /Android/i.test(navigator.userAgent || '') +
    ' debug=' + debugEnabled);
  if (canSpeak && !resolveVoice()) {
    scheduleVoiceResolution();
  }
  updateUi();
  if (readPreference(STORAGE_KEY) === '1') {
    // Restore the user's choice. The browser may refuse to start the mic
    // without a gesture; that path turns the mode off cleanly.
    enableVoice(false);
  }
})();
