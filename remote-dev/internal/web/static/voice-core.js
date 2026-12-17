(function () {
  'use strict';

  var RemoteDev = window.RemoteDev;

  function createVoiceCore(options) {
    options = options || {};
    var body = document.body;
    var speechClient = options.speechClient || window.SpeechClient;
    var voiceText = options.voiceText;
    var source = options.source;
    var toggle = document.getElementById('voice-toggle');
    if (!body || !body.classList.contains('terminal-body') || !toggle ||
      !speechClient || typeof speechClient.createSpeechController !== 'function' ||
      !voiceText || typeof voiceText.chunkSpeech !== 'function' ||
      !source || typeof source.start !== 'function' || typeof source.stop !== 'function' ||
      typeof options.dictate !== 'function') {
      // A required dependency failed to load. Leave Voice hidden and do not
      // fall back to browser speech.
      return null;
    }
    var showStatus = typeof options.showStatus === 'function' ? options.showStatus : function () {};
    toggle.hidden = false;

    var STORAGE_KEY = 'rd-voice';
    var MAX_UTTERANCE_CHARS = 200;
    var MAX_QUEUED_CHARS = 30000;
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

    var debugEnabled = debugRequested() || readPreference('rd-voice-debug') === '1';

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
    var sourceState = '';
    var sourceNote = '';
    var sourceRunning = false;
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
      } else if (sourceState === 'notice' && sourceNote) {
        title = sourceNote;
      } else if (status && !status.stt) {
        title = 'Voice on: reading replies; dictation is unavailable';
      } else if (status && !status.tts) {
        title = 'Voice on: dictating; reading replies is unavailable';
      } else if (sourceState === 'waiting') {
        title = sourceNote || 'Voice on; waiting for the voice source';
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
      showStatus(notice.message, true);
      updateUi();
    }

    function clearSpeechQueue() {
      queue = [];
      queuedChars = 0;
    }

    function onFinal(text) {
      if (!text) {
        return;
      }
      // The source adapter owns transcript routing and hands unheld text back
      // to the terminal facade for generic formatting and effects.
      options.dictate(text, navigator.language || 'en-US');
    }

    function onPhrase() {
      // The shared client stops playback and returns recognition to STT before
      // invoking this callback. Drop the remaining sentences so the reply does
      // not resume from the queue.
      clearSpeechQueue();
      debugLog('phrase interrupt');
      showStatus('Reading stopped.');
    }

    function ensureController() {
      if (controller) {
        return controller;
      }
      var headers = {};
      if (typeof body.dataset.csrf === 'string' && body.dataset.csrf) {
        headers['X-CSRF-Token'] = body.dataset.csrf;
      }
      // The BFF owns the allowlisted phrase profile. Leaving interrupt.profile
      // empty accepts the profile minted into the capability; a configured
      // mismatch disables interruption with a notice in the shared client.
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

    function setSourceStatus(value) {
      if (!value || typeof value !== 'object') {
        sourceState = '';
        sourceNote = '';
      } else {
        sourceState = typeof value.state === 'string' ? value.state : '';
        sourceNote = typeof value.noteText === 'string' ? value.noteText : '';
      }
      updateUi();
    }

    var host = {
      speak: function (text) {
        if (typeof text === 'string' && text) {
          enqueueSpeech(text);
        }
      },
      ttsAvailable: function () {
        return !!(status && status.tts);
      },
      requestTakeover: function () {
        voiceTakeover();
      },
      setSourceStatus: setSourceStatus,
      debug: debugLog
    };

    function startSource() {
      if (sourceRunning || !enabled || takeoverPaused || !status ||
        (!status.stt && !status.tts)) {
        return;
      }
      sourceRunning = true;
      source.start(host);
      if (typeof source.onVoiceStarted === 'function') {
        source.onVoiceStarted();
      }
    }

    function stopSource() {
      sourceRunning = false;
      sourceState = '';
      sourceNote = '';
      source.stop();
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
          startSource();
        } else {
          stopSource();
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
      stopSource();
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
      stopSource();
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
      if (RemoteDev && RemoteDev.term && typeof RemoteDev.term.focus === 'function') {
        RemoteDev.term.focus();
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
        stopSource();
        updateUi();
        return;
      }
      if (source && typeof source.onVisibilityVisible === 'function') {
        source.onVisibilityVisible();
      }
      if (enabled && !takeoverPaused) {
        startVoice(false);
      }
    });

    debugLog('init shared-client=' + (typeof speechClient.version === 'string' ? speechClient.version : '?') +
      ' debug=' + debugEnabled);
    updateUi();
    if (readPreference(STORAGE_KEY) === '1') {
      // Restore the user's choice. Chrome may refuse the microphone without a
      // gesture; the start failure path turns Voice off cleanly.
      enableVoice(false);
    }

    return {
      takeover: voiceTakeover,
      resume: voiceResume
    };
  }

  if (RemoteDev) {
    RemoteDev.voiceCore = {
      create: createVoiceCore
    };
  }
})();
