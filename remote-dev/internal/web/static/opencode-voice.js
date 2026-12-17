(function () {
  'use strict';

  var RemoteDev = window.RemoteDev;

  var MAX_MESSAGE_STREAMS = 64;
  var MAX_OPEN_CODE_PROMPTS = 8;
  var PROMPT_DISMISS_TIMEOUT_MS = 2000;
  var SKILL_RETRY_MS = 5000;
  var WAITING_TITLE = 'Voice on; waiting for the OpenCode service';

  function createOpenCodeVoice(options) {
    options = options || {};
    var logic = options.opencodeVoiceLogic;
    var voiceText = options.voiceText;
    var terminal = options.terminal;
    if (!logic || typeof logic.normalizePromptFrame !== 'function' ||
      typeof logic.normalizeTextFrame !== 'function' ||
      typeof logic.normalizeStatusState !== 'function' ||
      typeof logic.promptRoute !== 'function' ||
      typeof logic.promptSpeechText !== 'function' ||
      typeof logic.normalizeSkillNames !== 'function' ||
      typeof logic.skillCatalogFromPayload !== 'function' ||
      !voiceText || typeof voiceText.SpeechStream !== 'function' ||
      !terminal || typeof terminal.executeDictation !== 'function' ||
      typeof terminal.sendEscape !== 'function' ||
      typeof terminal.showStatus !== 'function' ||
      typeof terminal.getInputContext !== 'function' ||
      typeof terminal.onPaneChange !== 'function' ||
      typeof terminal.onPaneReset !== 'function') {
      return null;
    }

    var active = false;
    var host = null;
    var eventSource = null;
    var streamGeneration = 0;
    var messages = Object.create(null);
    var promptSeen = Object.create(null);
    var openCodePrompts = [];
    var promptDismiss = null;
    var openCodePane = false;
    var dictationSkills = [];
    var skillRefreshInFlight = false;
    var skillRefreshRetryTimer = 0;
    var skillRefreshRetryUsed = false;
    var textFrames = 0;

    function debugLog(message) {
      if (host && typeof host.debug === 'function') {
        host.debug(message);
      }
    }

    function setSourceStatus(state, noteText) {
      if (host && typeof host.setSourceStatus === 'function') {
        host.setSourceStatus({ state: state || '', noteText: noteText || '' });
      }
    }

    function clearPromptDismissTimer() {
      if (promptDismiss && promptDismiss.timer) {
        window.clearTimeout(promptDismiss.timer);
        promptDismiss.timer = 0;
      }
    }

    // Drop prompt and dismiss state. Held segments are not sent; when any were
    // held the existing terminal status tells the user why.
    function clearPromptState() {
      openCodePrompts = [];
      promptSeen = Object.create(null);
      if (!promptDismiss) {
        return;
      }
      var pending = promptDismiss;
      promptDismiss = null;
      if (pending.timer) {
        window.clearTimeout(pending.timer);
        pending.timer = 0;
      }
      if (pending.segments.length > 0) {
        terminal.showStatus('OpenCode prompt state cleared — held dictation was not sent.', true);
      }
    }

    function resetPromptState() {
      clearPromptState();
    }

    function activeOpenCodePrompt() {
      return openCodePrompts.length > 0 ? openCodePrompts[openCodePrompts.length - 1] : null;
    }

    function removeOpenCodePrompt(kind, id) {
      for (var index = openCodePrompts.length - 1; index >= 0; index -= 1) {
        if (openCodePrompts[index].kind === kind && openCodePrompts[index].id === id) {
          openCodePrompts.splice(index, 1);
        }
      }
    }

    function startPromptDismiss(prompt) {
      var hold = {
        kind: prompt.kind,
        id: prompt.id,
        segments: [],
        timer: 0
      };
      promptDismiss = hold;
      hold.timer = window.setTimeout(function () {
        hold.timer = 0;
        if (promptDismiss !== hold) {
          return;
        }
        promptDismiss = null;
        terminal.showStatus('The OpenCode prompt did not close — dictated text was not sent.', true);
      }, PROMPT_DISMISS_TIMEOUT_MS);
    }

    function applyPromptFrame(frame) {
      if (frame.action === 'open') {
        removeOpenCodePrompt(frame.kind, frame.id);
        if (openCodePrompts.length >= MAX_OPEN_CODE_PROMPTS) {
          openCodePrompts.shift();
        }
        openCodePrompts.push(frame);
        return;
      }
      removeOpenCodePrompt(frame.kind, frame.id);
      if (!promptDismiss || promptDismiss.kind !== frame.kind ||
        promptDismiss.id !== frame.id) {
        return;
      }
      var pending = promptDismiss;
      promptDismiss = null;
      if (pending.timer) {
        window.clearTimeout(pending.timer);
        pending.timer = 0;
      }
      for (var index = 0; index < pending.segments.length; index += 1) {
        // Re-route through current prompt policy. Any newer active prompt
        // still governs the released segment; this avoids typing into a
        // permission prompt that appeared while the form was dismissing.
        dictate(pending.segments[index].transcript, pending.segments[index].lang);
      }
    }

    function skillTransform() {
      return function (text) {
        return logic.normalizeSkillNames(text, dictationSkills);
      };
    }

    function dictate(transcript, lang) {
      var context = terminal.getInputContext() || {};
      var gate = openCodePane && context.alternate === true;
      var promptPlan = logic.promptRoute(activeOpenCodePrompt(), {
        opencode: gate,
        buffer: context.bufferOn === true
      });
      if (promptPlan === 'hold-permission') {
        terminal.showStatus('OpenCode permission prompt is open — choose with keys.', true);
        return;
      }
      if (promptPlan === 'dismiss-form') {
        var activePrompt = activeOpenCodePrompt();
        if (!promptDismiss) {
          if (!terminal.sendEscape()) {
            terminal.showStatus('Could not dismiss the OpenCode prompt.', true);
            return;
          }
          startPromptDismiss(activePrompt);
        }
        if (promptDismiss && promptDismiss.kind === activePrompt.kind &&
          promptDismiss.id === activePrompt.id && promptDismiss.segments.length < 8) {
          promptDismiss.segments.push({ transcript: transcript, lang: lang });
        }
        return;
      }
      terminal.executeDictation(
        transcript, lang, gate ? skillTransform() : null);
    }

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

    function onText(frame) {
      frame = logic.normalizeTextFrame(frame);
      if (!frame) {
        return;
      }
      var key = frame.sessionID + '|' + frame.messageID;
      var stream = messages[key];
      if (!stream) {
        stream = new voiceText.SpeechStream(function (text) {
          if (host && active) {
            host.speak(text);
          }
        });
        messages[key] = stream;
        pruneMessages();
      }
      if (frame.event === 'delta') {
        if (typeof frame.delta !== 'string') {
          return;
        }
        textFrames += 1;
        if (textFrames === 1 || textFrames % 10 === 0) {
          debugLog('delta n=' + textFrames + ' ord=' + frame.ordinal +
            ' len=' + frame.delta.length);
        }
        var partKey = typeof frame.ordinal === 'number' && isFinite(frame.ordinal)
          ? frame.ordinal
          : undefined;
        stream.delta(partKey, frame.delta);
        return;
      }
      if (frame.event === 'ended') {
        debugLog('ended ord=' + frame.ordinal + ' frames=' + textFrames);
        stream.end();
        delete messages[key];
      }
    }

    function onPrompt(frame) {
      frame = logic.normalizePromptFrame(frame);
      if (!frame) {
        return;
      }
      applyPromptFrame(frame);
      var key = frame.kind + '|' + frame.id;
      if (frame.action === 'closed') {
        delete promptSeen[key];
        return;
      }
      if (promptSeen[key]) {
        return;
      }
      promptSeen[key] = true;
      if (!host || !host.ttsAvailable()) {
        return;
      }
      var text = logic.promptSpeechText(frame);
      if (text) {
        host.speak(text);
      }
    }

    function openEvents() {
      if (eventSource || !active) {
        return;
      }
      if (typeof window.EventSource !== 'function') {
        var unavailable = host && host.ttsAvailable()
          ? 'Reading replies is unavailable in this browser.'
          : 'Prompt-aware dictation is unavailable in this browser.';
        setSourceStatus('notice', unavailable);
        return;
      }
      setSourceStatus('connecting', '');
      var generation = streamGeneration + 1;
      streamGeneration = generation;
      var currentSource;
      try {
        currentSource = new window.EventSource('/api/voice/stream');
      } catch (error) {
        streamGeneration += 1;
        setSourceStatus('', '');
        return;
      }
      eventSource = currentSource;

      function isCurrent() {
        return active && eventSource === currentSource &&
          streamGeneration === generation;
      }

      currentSource.onopen = function () {
        if (!isCurrent()) {
          return;
        }
        resetPromptState();
        messages = Object.create(null);
        setSourceStatus('open', '');
      };
      currentSource.onerror = function () {
        if (!isCurrent()) {
          return;
        }
        // EventSource reconnects on its own; keep the mode on. Prompt state is
        // cleared because events missed while disconnected cannot be trusted.
        resetPromptState();
        setSourceStatus('waiting', WAITING_TITLE);
      };
      currentSource.addEventListener('status', function (event) {
        if (!isCurrent()) {
          return;
        }
        var payload = null;
        try {
          payload = JSON.parse(event.data);
        } catch (error) {
          payload = null;
        }
        var state = logic.normalizeStatusState(payload);
        setSourceStatus(state, state === 'waiting' ? WAITING_TITLE : '');
      });
      currentSource.addEventListener('text', function (event) {
        if (!isCurrent()) {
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
      currentSource.addEventListener('prompt', function (event) {
        if (!isCurrent()) {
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
      currentSource.addEventListener('session', function () {
        if (!isCurrent()) {
          return;
        }
        resetPromptState();
      });
      currentSource.addEventListener('replaced', function () {
        if (!isCurrent()) {
          return;
        }
        // Another client owns the stream. Close instead of reconnecting, or
        // the two clients would replace each other in a loop.
        if (host && typeof host.requestTakeover === 'function') {
          host.requestTakeover();
        }
      });
    }

    function closeEvents() {
      streamGeneration += 1;
      if (eventSource) {
        var closing = eventSource;
        eventSource = null;
        try {
          closing.close();
        } catch (error) {
          // Already closed.
        }
      }
      messages = Object.create(null);
      resetPromptState();
    }

    function refreshDictationSkills() {
      if (!openCodePane || skillRefreshInFlight || typeof window.fetch !== 'function') {
        return;
      }
      skillRefreshInFlight = true;
      var requestOptions = { credentials: 'same-origin', cache: 'no-store' };
      if (typeof AbortSignal !== 'undefined' && typeof AbortSignal.timeout === 'function') {
        requestOptions.signal = AbortSignal.timeout(10000);
      }
      window.fetch('/api/skills', requestOptions).then(function (response) {
        if (!response.ok) {
          throw new Error('skills unavailable');
        }
        return response.json();
      }).then(function (payload) {
        var catalog = logic.skillCatalogFromPayload(payload);
        if (catalog === null) {
          throw new Error('skills malformed');
        }
        dictationSkills = catalog;
        skillRefreshRetryUsed = false;
      }).catch(function () {
        if (openCodePane && !skillRefreshRetryUsed) {
          skillRefreshRetryUsed = true;
          skillRefreshRetryTimer = window.setTimeout(function () {
            skillRefreshRetryTimer = 0;
            refreshDictationSkills();
          }, SKILL_RETRY_MS);
        }
      }).finally(function () {
        skillRefreshInFlight = false;
      });
    }

    function requestDictationSkills() {
      if (skillRefreshRetryTimer) {
        window.clearTimeout(skillRefreshRetryTimer);
        skillRefreshRetryTimer = 0;
      }
      skillRefreshRetryUsed = false;
      refreshDictationSkills();
    }

    terminal.onPaneChange(function (openCode) {
      var wasOpenCode = openCodePane;
      openCodePane = openCode === true;
      if (openCodePane && !wasOpenCode) {
        requestDictationSkills();
      }
    });
    terminal.onPaneReset(function () {
      openCodePane = false;
    });

    function start(sourceHost) {
      if (active) {
        return;
      }
      host = sourceHost;
      active = true;
      openEvents();
    }

    function stop() {
      if (!active && !eventSource) {
        return;
      }
      active = false;
      if (promptDismiss) {
        clearPromptDismissTimer();
      }
      closeEvents();
      promptDismiss = null;
      host = null;
    }

    function onVoiceStarted() {
      if (openCodePane) {
        requestDictationSkills();
      }
    }

    function onVisibilityVisible() {
      if (openCodePane) {
        requestDictationSkills();
      }
    }

    return {
      start: start,
      stop: stop,
      dictate: dictate,
      onVoiceStarted: onVoiceStarted,
      onVisibilityVisible: onVisibilityVisible
    };
  }

  if (RemoteDev) {
    RemoteDev.opencodeVoice = {
      create: createOpenCodeVoice
    };
  }
})();
