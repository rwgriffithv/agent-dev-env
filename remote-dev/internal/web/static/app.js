(function () {
  'use strict';

  var body = document.body;
  if (!body || !body.classList.contains('terminal-body')) {
    return;
  }
  var clientLogic = window.RemoteDev && window.RemoteDev.logic;
  if (!clientLogic) {
    // client-logic.js is versioned and loaded immediately before this file.
    return;
  }

  // Storage is best-effort: private modes and storage policies can throw, and
  // the terminal must still open with in-memory preferences.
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

  var csrf = body.dataset.csrf || '';
  var terminalElement = document.getElementById('terminal');
  var statusDot = document.getElementById('status-dot');
  var statusText = document.getElementById('status-text');
  var overlay = document.getElementById('overlay');
  var overlayText = document.getElementById('overlay-text');
  var reconnectButton = document.getElementById('reconnect');
  var killButton = document.getElementById('kill-session');
  var resetButton = document.getElementById('reset-session');
  var tabsToggle = document.getElementById('tabs-toggle');
  var tabsPanel = document.getElementById('tabs-panel');
  var tabsList = document.getElementById('tabs-list');
  var tabsStatus = document.getElementById('tabs-status');
  var bufferToggle = document.getElementById('buffer-toggle');
  var bufferPanel = document.getElementById('buffer-panel');
  var bufferView = document.getElementById('buffer-view');
  var bufferCount = document.getElementById('buffer-count');
  var bufferStatus = document.getElementById('buffer-status');
  var bufferSend = document.getElementById('buffer-send');
  var terminalStatus = document.getElementById('terminal-status');
  var copySelectionButton = document.getElementById('copy-selection');

  // Phones redraw the full OpenCode alternate screen on every keystroke, so
  // keep the render budget smaller there: no cursor blink and a shorter
  // scrollback. Desktop keeps the larger buffer.
  var compact = window.matchMedia('(max-width: 720px)').matches;

  // Pane state starts safe (TUI-safe) until the server's ready message arrives.
  // The publisher only sends a pane message when the public mode changes.
  var paneAlternate = true;
  var paneMouse = true;
  var paneMode = '';
  var paneOpenCode = false;
  // Exact skill IDs for dictation, scoped to the page session and refreshed
  // from the authenticated same-origin endpoint.
  var dictationSkills = [];
  var openCodePrompts = [];
  var promptDismiss = null;
  var MAX_OPEN_CODE_PROMPTS = 8;
  var PROMPT_DISMISS_TIMEOUT_MS = 2000;
  var skillRefreshInFlight = false;
  var skillRefreshRetryTimer = 0;
  var skillRefreshRetryUsed = false;
  var wheelPending = 0;
  var scrollPending = 0;
  var scrollTimer = null;
  var statusTimer = null;
  var readyTimer = null;
  var SCROLL_FLUSH_MS = 50;
  var SCROLL_LINES_PER_FRAME = 24;
  var MAX_PENDING_SCROLL_LINES = 240;
  var READY_TIMEOUT_MS = 5000;
  var STATUS_TIMEOUT_MS = 5000;

  var fontSize = (function () {
    var stored = parseInt(readPreference('rd-font-size') || '', 10);
    if (stored >= 10 && stored <= 24) {
      return stored;
    }
    return compact ? 13 : 14;
  })();

  var term = new Terminal({
    cursorBlink: !compact,
    scrollback: compact ? 2000 : 5000,
    fontSize: fontSize,
    fontFamily: '"SFMono-Regular", ui-monospace, "Cascadia Mono", Menlo, Consolas, monospace',
    allowProposedApi: false,
    macOptionClickForcesSelection: true,
    theme: {
      background: '#111417',
      foreground: '#e6e6e6',
      cursor: '#7dd3a8',
      selectionBackground: '#334155'
    }
  });
  var fitAddon = new FitAddon.FitAddon();
  term.loadAddon(fitAddon);
  term.open(terminalElement);

  // Shell wheel handling goes through the server so it scrolls tmux history
  // instead of emitting arrows into bash. TUI and mouse-tracking apps keep
  // xterm's native wheel path byte-for-byte.
  if (typeof term.attachCustomWheelEventHandler === 'function') {
    term.attachCustomWheelEventHandler(function (event) {
      if (scrollMode() !== 'shell') {
        return true;
      }
      if (event.ctrlKey) {
        return false;
      }
      event.preventDefault();
      var pixels = clientLogic.wheelPixels(event.deltaY, event.deltaMode, term.rows);
      if (pixels === 0) {
        return false;
      }
      // Positive lines mean older output; a positive wheel delta means newer.
      var reduced = clientLogic.reduceWheel(
        wheelPending, -pixels, 24, SCROLL_LINES_PER_FRAME);
      wheelPending = reduced.pending;
      if (reduced.lines !== 0) {
        queueScroll(reduced.lines);
      }
      return false;
    });
  }

  // Gboard and SwiftKey edit the hidden textarea anywhere, not just at the
  // end: a tapped suggestion replaces a word. xterm.js 6.0.0 diffs the
  // textarea as if text were only appended, so it re-sends the whole textarea
  // (and the terminal shows the current line again), and its deferred read can
  // miss the IME edit entirely. After an IME keydown (keyCode 229), outside a
  // composition, take those edits over: compare the textarea with what was
  // already sent, erase with backspaces to the first difference, then send the
  // rest. Normal keys and CJK compositions stay with xterm.js.
  var inputMirror = (function () {
    var ta = term.textarea;
    if (!ta) {
      return { reset: function () {} };
    }
    var sent = ta.value;
    var composing = false;
    var imeKey = false;
    var finalizing = false;
    var finalizeTimer = null;

    function resync() {
      Promise.resolve().then(function () {
        sent = ta.value;
      });
    }

    // xterm's compositionend finalize runs on a 0 ms timer and reads the
    // textarea then. Hold off the mirror until that send lands, and stop the
    // input event from also being forwarded by xterm's insertText path.
    function noteSent() {
      if (finalizing) {
        finalizing = false;
        if (finalizeTimer) {
          window.clearTimeout(finalizeTimer);
          finalizeTimer = null;
        }
      }
      resync();
    }

    function countCodePoints(value) {
      var count = 0;
      for (var i = 0; i < value.length; i++) {
        var code = value.charCodeAt(i);
        if (code >= 0xd800 && code <= 0xdbff && i + 1 < value.length) {
          var next = value.charCodeAt(i + 1);
          if (next >= 0xdc00 && next <= 0xdfff) {
            i += 1;
          }
        }
        count += 1;
      }
      return count;
    }

    // Capture on the terminal host runs before xterm's listeners on the
    // textarea, so stopping propagation here keeps the broken path out.
    terminalElement.addEventListener('keydown', function (event) {
      if (event.target !== ta || composing || event.isComposing) {
        return;
      }
      imeKey = event.keyCode === 229;
      if (imeKey) {
        event.stopImmediatePropagation();
      }
    }, true);

    terminalElement.addEventListener('input', function (event) {
      if (event.target !== ta || event.isComposing) {
        return;
      }
      if (composing) {
        return;
      }
      if (finalizing) {
        // xterm's deferred composition finalize owns this edit; forwarding it
        // here as well would send the text twice.
        event.stopImmediatePropagation();
        return;
      }
      // xterm already sends plain insertText itself; only mirror the paths it
      // does not handle (Gboard's keyCode 229 edits, autocorrect replacement,
      // and IME deletions).
      var imeInput = imeKey || event.inputType === 'insertReplacementText' ||
        event.inputType === 'deleteContentBackward' || event.inputType === 'deleteContentForward';
      if (!imeInput) {
        resync();
        return;
      }
      event.stopImmediatePropagation();
      var value = ta.value;
      if (value === sent) {
        return;
      }
      var same = 0;
      while (same < sent.length && same < value.length && sent.charAt(same) === value.charAt(same)) {
        same += 1;
      }
      // Do not split a surrogate pair; erase it as one code point.
      if (same > 0) {
        var previous = sent.charCodeAt(same - 1);
        if (previous >= 0xd800 && previous <= 0xdbff) {
          same -= 1;
        }
      }
      var erase = countCodePoints(sent.substring(same));
      var data = new Array(erase + 1).join('\u007f') + value.substring(same);
      sent = value;
      if (data) {
        term.input(data, true);
      }
    }, true);

    terminalElement.addEventListener('compositionstart', function () {
      composing = true;
      imeKey = false;
      finalizing = false;
      if (finalizeTimer) {
        window.clearTimeout(finalizeTimer);
        finalizeTimer = null;
      }
    }, true);
    terminalElement.addEventListener('compositionend', function () {
      composing = false;
      finalizing = true;
      if (finalizeTimer) {
        window.clearTimeout(finalizeTimer);
      }
      finalizeTimer = window.setTimeout(function () {
        finalizeTimer = null;
        finalizing = false;
        resync();
      }, 150);
    }, true);
    // xterm clears the textarea on Enter, Ctrl+C, and blur, and sends
    // compositions itself; start again from what is actually there.
    term.onData(noteSent);
    ta.addEventListener('focus', resync);
    ta.addEventListener('blur', resync);

    return {
      reset: function () {
        composing = false;
        imeKey = false;
        finalizing = false;
        if (finalizeTimer) {
          window.clearTimeout(finalizeTimer);
          finalizeTimer = null;
        }
        sent = ta.value;
      }
    };
  })();


  // xterm.js reads clipboard data itself and clears its hidden textarea, but it
  // does not cancel the browser's default insertion, which happens after the
  // event handlers. On Android that leaves pasted text behind as IME residue
  // that can be re-sent during later typing ("text pastes itself back in").
  // Cancel only the default insertion; xterm's own paste handler still runs.
  if (term.textarea) {
    term.textarea.addEventListener('paste', function (event) {
      event.preventDefault();
    }, true);
  }

  // In Buffer mode xterm's bracketed-paste path must not run: the paste is text
  // for the compose box, inserted at the caret. Capture on the terminal host so
  // this runs before xterm's textarea listener.
  terminalElement.addEventListener('paste', function (event) {
    if (!fullBuffer) {
      return;
    }
    event.preventDefault();
    event.stopImmediatePropagation();
    var text = event.clipboardData && event.clipboardData.getData('text/plain');
    if (text) {
      insertPastedText(text);
    }
  }, true);

  // xterm.js handles `contextmenu` by copying the current selection into its
  // hidden textarea and selecting it (its desktop X11 primary-selection path).
  // A long-press on a touch screen fires the same event, and Android then
  // treats that value as IME state; the next keystrokes can commit it into the
  // PTY as duplicated input. Touch has no middle-click paste, so drop the
  // context menu there and clear any residue. A mouse right-click on a hybrid
  // device is left alone because only a recent touch qualifies.
  var lastTouchAt = 0;
  function markTouch() {
    lastTouchAt = Date.now();
  }
  terminalElement.addEventListener('touchstart', markTouch, { passive: true, capture: true });
  terminalElement.addEventListener('touchend', markTouch, { passive: true, capture: true });
  terminalElement.addEventListener('touchcancel', markTouch, { passive: true, capture: true });
  terminalElement.addEventListener('contextmenu', function (event) {
    if (Date.now() - lastTouchAt > 2000) {
      return;
    }
    event.preventDefault();
    event.stopImmediatePropagation();
    clearInputResidue();
  }, true);

  // Desktop Copy. The control keeps focus on the hidden terminal textarea via
  // mousedown+preventDefault, so clicking Copy does not collapse the xterm
  // selection. Select text natively: Shift-drag (Option-drag on macOS) forces
  // selection through a mouse-tracking app.
  if (copySelectionButton) {
    copySelectionButton.addEventListener('mousedown', function (event) {
      event.preventDefault();
    });
    copySelectionButton.addEventListener('click', copySelectionToClipboard);
  }
  if (typeof term.onSelectionChange === 'function') {
    term.onSelectionChange(updateCopyButton);
  }

  var socket = null;
  var reconnectAttempt = 0;
  var reconnectTimer = null;
  var ctrlLatched = false;
  var altLatched = false;
  var encoder = new TextEncoder();
  // A failed WebSocket upgrade (for example, an expired session) reaches the
  // browser as close code 1006 with no HTTP status. Retry a few times for a
  // transient network drop, then probe the session instead of navigating
  // blindly to /login: /login redirects back to / when the session is valid, so
  // navigating there on every transport drop turns a flaky network into a
  // page-reload loop.
  var MAX_HANDSHAKE_RETRIES = 3;
  // The server pings every 5 s. A 75 s silence means the socket is dead even
  // if the browser never delivered a close event (a common result of
  // backgrounding a mobile tab).
  var STALE_AFTER_MS = 75000;
  var WATCHDOG_INTERVAL_MS = 15000;
  var lastInbound = 0;
  var watchdogTimer = null;
  var probing = false;

  function setStatus(state) {
    if (statusDot) {
      statusDot.dataset.state = state;
      statusDot.title = state;
    }
    if (statusText) {
      var label = state === 'online' ? 'Connected'
        : (state === 'offline' ? 'Disconnected' : 'Connecting');
      if (statusText.textContent !== label) {
        statusText.textContent = label;
      }
    }
  }

  // Scroll/copy-mode errors are statuses, not terminal writes: a local write
  // would corrupt a frozen TUI or copy-mode view.
  function showTerminalStatus(message, isError) {
    if (!terminalStatus) {
      return;
    }
    if (statusTimer) {
      window.clearTimeout(statusTimer);
      statusTimer = null;
    }
    terminalStatus.textContent = message || '';
    terminalStatus.classList.toggle('error', !!isError);
    terminalStatus.hidden = !message;
    if (message) {
      statusTimer = window.setTimeout(function () {
        statusTimer = null;
        terminalStatus.hidden = true;
        terminalStatus.textContent = '';
      }, STATUS_TIMEOUT_MS);
    }
  }

  // The live class changes as soon as xterm enters mouse tracking; the pane
  // booleans from the server can be up to one poll interval behind.
  function liveMouseEvents() {
    return !!(term.element && term.element.classList.contains('enable-mouse-events'));
  }

  function scrollMode() {
    return clientLogic.scrollMode(paneAlternate, paneMouse, liveMouseEvents());
  }

  function clearReadyTimeout() {
    if (readyTimer) {
      window.clearTimeout(readyTimer);
      readyTimer = null;
    }
  }

  function armReadyTimeout() {
    clearReadyTimeout();
    readyTimer = window.setTimeout(function () {
      readyTimer = null;
      showTerminalStatus('The terminal did not become ready. Reconnecting…', true);
      reconnectNow();
    }, READY_TIMEOUT_MS);
  }

  // Clear client-side scroll work without touching typed input. Full-buffer
  // text is user-owned and must survive this; the mobile touch accumulators are
  // closure-local, so they are cleared through the mobile bridge.
  function cancelPendingScroll() {
    if (scrollTimer) {
      window.clearTimeout(scrollTimer);
      scrollTimer = null;
    }
    scrollPending = 0;
    wheelPending = 0;
    if (window.RemoteDev && typeof window.RemoteDev.cancelMobileScroll === 'function') {
      window.RemoteDev.cancelMobileScroll();
    }
  }

  function sendScrollEnd() {
    return sendControl({ type: 'scroll-end' });
  }

  function scheduleScrollFlush() {
    if (scrollTimer) {
      return;
    }
    scrollTimer = window.setTimeout(flushScroll, SCROLL_FLUSH_MS);
  }

  // Signed lines: positive is older output. Coalesce for battery and latency,
  // cap the pending total, and let the server drop excess frames.
  function queueScroll(lines) {
    var value = Math.trunc(Number(lines));
    if (!isFinite(value) || value === 0) {
      return;
    }
    scrollPending += value;
    if (scrollPending > MAX_PENDING_SCROLL_LINES) {
      scrollPending = MAX_PENDING_SCROLL_LINES;
    } else if (scrollPending < -MAX_PENDING_SCROLL_LINES) {
      scrollPending = -MAX_PENDING_SCROLL_LINES;
    }
    scheduleScrollFlush();
  }

  function flushScroll() {
    scrollTimer = null;
    if (scrollPending === 0) {
      return;
    }
    if (!socket || socket.readyState !== WebSocket.OPEN || scrollMode() !== 'shell') {
      scrollPending = 0;
      return;
    }
    var lines = scrollPending;
    if (lines > SCROLL_LINES_PER_FRAME) {
      lines = SCROLL_LINES_PER_FRAME;
    } else if (lines < -SCROLL_LINES_PER_FRAME) {
      lines = -SCROLL_LINES_PER_FRAME;
    }
    scrollPending -= lines;
    if (!sendControl({ type: 'scroll', lines: lines })) {
      scrollPending = 0;
      return;
    }
    if (scrollPending !== 0) {
      scheduleScrollFlush();
    }
  }

  function fitIfDimensionsChanged() {
    var cols = term.cols;
    var rows = term.rows;
    try {
      fitAddon.fit();
    } catch (error) {
      return;
    }
    if (term.cols !== cols || term.rows !== rows) {
      sendResize();
    }
  }

  function setPaneMode(alternate, mouse) {
    var next = alternate ? 'tui' : (mouse ? 'mouse' : 'shell');
    paneAlternate = alternate;
    paneMouse = mouse;
    if (next === paneMode) {
      return;
    }
    var changed = paneMode !== '';
    paneMode = next;
    body.classList.toggle('tui-view', next === 'tui');
    body.classList.toggle('mouse-view', next === 'mouse');
    body.classList.toggle('shell-view', next === 'shell');
    // Duplicate pane state from the publisher must not interrupt a gesture.
    if (changed) {
      cancelPendingScroll();
      sendScrollEnd();
    }
    fitIfDimensionsChanged();
  }

  // The server sends explicit booleans. A malformed or missing field means the
  // safe TUI state, never truthy coercion and never a synthetic shell. The
  // opencode flag is the one fail-closed exception: only an explicit true arms
  // dictation normalization, and a false -> true transition refreshes the
  // catalog even when Voice was enabled before OpenCode started.
  function applyPaneState(message) {
    var alternate = typeof message.alternate === 'boolean' ? message.alternate : true;
    var mouse = typeof message.mouse === 'boolean' ? message.mouse : true;
    var opencode = message.opencode === true;
    var wasOpenCode = paneOpenCode;
    paneOpenCode = opencode;
    setPaneMode(alternate, mouse);
    if (opencode && !wasOpenCode) {
      requestDictationSkills();
    }
  }

  // Fetch the exact skill catalog. One request is in flight at a time;
  // failures keep the last successful list. A single retry covers a transient
  // OpenCode start; the next trigger is a pane transition, Voice enable, or
  // page visibility.
  function refreshDictationSkills() {
    if (!paneOpenCode || skillRefreshInFlight || typeof window.fetch !== 'function') {
      return;
    }
    skillRefreshInFlight = true;
    var options = { credentials: 'same-origin', cache: 'no-store' };
    if (typeof AbortSignal !== 'undefined' && typeof AbortSignal.timeout === 'function') {
      options.signal = AbortSignal.timeout(10000);
    }
    window.fetch('/api/skills', options).then(function (response) {
      if (!response.ok) {
        throw new Error('skills unavailable');
      }
      return response.json();
    }).then(function (payload) {
      var catalog = clientLogic.skillCatalogFromPayload(payload);
      if (catalog === null) {
        throw new Error('skills malformed');
      }
      dictationSkills = catalog;
      skillRefreshRetryUsed = false;
    }).catch(function () {
      if (paneOpenCode && !skillRefreshRetryUsed) {
        skillRefreshRetryUsed = true;
        skillRefreshRetryTimer = window.setTimeout(function () {
          skillRefreshRetryTimer = 0;
          refreshDictationSkills();
        }, 5000);
      }
    }).finally(function () {
      skillRefreshInFlight = false;
    });
  }

  // A new external trigger gets a fresh retry budget. Any pending retry is
  // superseded by this request.
  function requestDictationSkills() {
    if (skillRefreshRetryTimer) {
      window.clearTimeout(skillRefreshRetryTimer);
      skillRefreshRetryTimer = 0;
    }
    skillRefreshRetryUsed = false;
    refreshDictationSkills();
  }

  function updateCopyButton() {
    if (!copySelectionButton) {
      return;
    }
    var has = typeof term.hasSelection === 'function' && term.hasSelection();
    copySelectionButton.hidden = !(has && term.getSelection().length > 0);
  }

  function copySelectionToClipboard() {
    var selection = term.getSelection();
    if (!selection) {
      showTerminalStatus('Select text in the terminal first.', true);
      term.focus();
      return;
    }
    var result;
    try {
      result = window.RemoteDev.copySelection(selection);
    } catch (error) {
      result = false;
    }
    Promise.resolve(result).then(function (ok) {
      showTerminalStatus(ok ? 'Copied selection.' : 'Copy failed — the clipboard is unavailable.', !ok);
      term.focus();
    }).catch(function () {
      showTerminalStatus('Copy failed — the clipboard is unavailable.', true);
      term.focus();
    });
  }

  function showOverlay(text, showReconnect, showReset, reconnectLabel) {
    if (!overlay) {
      return;
    }
    var wasHidden = overlay.hidden;
    overlay.hidden = false;
    if (overlayText) {
      overlayText.textContent = text;
    }
    if (reconnectButton) {
      reconnectButton.hidden = !showReconnect;
      reconnectButton.textContent = reconnectLabel || 'Reconnect';
    }
    if (killButton) {
      killButton.hidden = !showReset;
    }
    // Do not steal focus for the passive "Connecting…" overlay. A dialog with
    // an action moves focus to that action so keyboard and screen-reader users
    // can recover without hunting for it.
    if (wasHidden && (showReconnect || showReset)) {
      var target = reconnectButton && !reconnectButton.hidden
        ? reconnectButton
        : (killButton && !killButton.hidden ? killButton : overlay);
      if (target && typeof target.focus === 'function') {
        target.focus();
      }
    }
  }

  function hideOverlay() {
    if (!overlay) {
      return;
    }
    var hadFocus = overlay.contains(document.activeElement);
    overlay.hidden = true;
    if (hadFocus) {
      term.focus();
    }
  }

  // Counts input frames actually sent to the PTY. The mobile wheel bridge uses
  // this to tell whether xterm.js translated a synthetic wheel event into
  // terminal input; if it did not, the bridge sends the sequence directly.
  var sentCount = 0;

  function sendRaw(data) {
    // A key must follow the server-side copy-mode cancel, so pending scroll is
    // dropped before any input frame, including keybar/paste/voice paths that
    // bypass sendInput.
    cancelPendingScroll();
    if (socket && socket.readyState === WebSocket.OPEN) {
      socket.send(encoder.encode(data));
      sentCount += 1;
      return true;
    }
    return false;
  }

  // Printable input is always coalesced for a fixed window and sent in a single
  // frame, which reduces WebSocket frames and PTY writes during fast typing.
  // Control sequences, Enter, Tab, shortcuts, paste, and key-bar actions flush
  // immediately, so OpenCode autocomplete, raw-mode programs, and tmux bindings
  // keep their normal behavior.
  //
  // The top-bar toggle switches to a "full buffer": typed and dictated text
  // goes into an on-screen box instead of the PTY. Backspace edits that box.
  // The arrow sends the box without a newline; Enter sends it with one. Both
  // clear the box and keep the mode armed; the toggle is the only way off.
  var BATCH_WINDOW_MS = 100;
  var BATCH_MAX_CHARS = 256;
  // Worst case is 4 UTF-8 bytes per code point, so 8,000 x 4 = 32,000 bytes
  // plus the Enter path's one byte, well under wsReadLimit (64 KiB). The cap
  // is low enough to leave headroom for the mobile DOM render as well.
  var FULL_BUFFER_MAX_CHARS = 8000;
  // The Clear key and standalone spoken "clear" share the readline ^A ^K
  // macro. In Buffer mode sendInput feeds it to bufferEdit, which clears the
  // box; in shell mode it flushes pending text and sends both control bytes.
  var CLEAR_LINE_MACRO = '\u0001\u000b';
  var fullBuffer = readPreference('rd-full-buffer') === '1';
  var inputBuffer = '';
  var inputTimer = null;
  var bufferText = '';
  var bufferCursor = 0;
  var killBuffer = '';

  function flushInput() {
    if (inputTimer) {
      window.clearTimeout(inputTimer);
      inputTimer = null;
    }
    if (!inputBuffer) {
      return;
    }
    var pending = inputBuffer;
    inputBuffer = '';
    sendRaw(pending);
  }

  function renderBufferView(notice) {
    if (!bufferView) {
      return;
    }
    bufferCursor = clientLogic.snapCursor(bufferText, bufferCursor);
    bufferView.textContent = '';
    bufferView.dataset.empty = bufferText ? 'false' : 'true';
    if (bufferCursor > 0) {
      bufferView.appendChild(document.createTextNode(bufferText.substring(0, bufferCursor)));
    }
    var caret = document.createElement('span');
    caret.className = 'buffer-caret';
    caret.setAttribute('aria-hidden', 'true');
    bufferView.appendChild(caret);
    if (bufferCursor < bufferText.length) {
      bufferView.appendChild(document.createTextNode(bufferText.substring(bufferCursor)));
    }
    if (bufferView.scrollHeight > bufferView.clientHeight) {
      var top = caret.offsetTop;
      var bottom = top + caret.offsetHeight;
      if (top < bufferView.scrollTop) {
        bufferView.scrollTop = top;
      } else if (bottom > bufferView.scrollTop + bufferView.clientHeight) {
        bufferView.scrollTop = bottom - bufferView.clientHeight;
      }
    }
    var length = clientLogic.bufferLength(bufferText);
    if (bufferCount) {
      bufferCount.textContent = clientLogic.bufferCountLabel(
        length,
        FULL_BUFFER_MAX_CHARS
      );
      bufferCount.classList.toggle('at-limit', length >= FULL_BUFFER_MAX_CHARS);
    }
    var message = length >= FULL_BUFFER_MAX_CHARS
      ? 'Buffer full — further text is not added.'
      : (notice || '');
    if (bufferStatus && message !== bufferStatus.textContent) {
      bufferStatus.textContent = message;
    }
  }

  // Drop state owned by the transport: the hidden textarea, the IME mirror,
  // and the short coalescing window. The full-buffer box is user-owned and is
  // deliberately left alone so text survives a reconnect.
  function clearTransportInput() {
    if (inputTimer) {
      window.clearTimeout(inputTimer);
      inputTimer = null;
    }
    inputBuffer = '';
    if (term.textarea && term.textarea.value) {
      term.textarea.value = '';
    }
    inputMirror.reset();
  }

  // Send whatever is visible in the full-buffer box as one frame. Keep the
  // text if the socket is not open, so the user can retry instead of losing it.
  function sendBufferedFrame() {
    if (!bufferText) {
      return true;
    }
    if (!sendRaw(bufferText)) {
      return false;
    }
    bufferText = '';
    bufferCursor = 0;
    renderBufferView();
    return true;
  }

  function applyBufferResult(result) {
    bufferText = result.text;
    bufferCursor = result.cursor;
    killBuffer = result.kill;
  }

  function handleFullBufferInput(data) {
    var result = clientLogic.bufferEdit({
      text: bufferText,
      cursor: bufferCursor,
      kill: killBuffer
    }, data, FULL_BUFFER_MAX_CHARS);
    switch (result.action) {
      case 'send-stay':
        // Send the text and Enter as separate frames. A combined frame is
        // treated as a paste by TUI composers such as OpenCode, which inserts
        // a newline instead of submitting.
        var frames = clientLogic.bufferSubmitFrames(result.payload);
        if (frames.text && !sendRaw(frames.text)) {
          renderBufferView('Could not send — the buffer was kept.');
          return;
        }
        applyBufferResult(result);
        renderBufferView();
        if (frames.enter && !sendRaw('\r')) {
          renderBufferView('Could not send Enter — press Enter.');
        }
        return;
      case 'limit':
        applyBufferResult(result);
        renderBufferView('Buffer full — further text is not added.');
        return;
      case 'none':
      default:
        applyBufferResult(result);
        renderBufferView();
    }
  }

  // Clipboard paste while Buffer is active inserts at the caret. Line breaks
  // become spaces so a pasted block cannot submit the buffer by accident.
  function insertPastedText(text) {
    if (!text) {
      return;
    }
    var result = clientLogic.pasteBuffer({
      text: bufferText,
      cursor: bufferCursor,
      kill: killBuffer
    }, text, FULL_BUFFER_MAX_CHARS);
    applyBufferResult(result);
    renderBufferView(result.action === 'limit'
      ? 'Buffer full — the paste was truncated.'
      : '');
    term.focus();
  }

  function pasteRemote(text) {
    if (!text) {
      return;
    }
    if (fullBuffer) {
      insertPastedText(text);
      return;
    }
    sendInput(text);
  }

  // Key-bar keys are terminal actions, not buffer text. They flush the short
  // coalescing window so ordering is preserved, but never send the buffer.
  function sendKey(payload) {
    if (!payload) {
      return;
    }
    flushInput();
    sendRaw(payload);
  }

  // Translate a keydown on the focusable buffer view into the same xterm-style
  // input chunk the terminal path produces. This lets keyboard and screen
  // reader users edit the buffer without focusing xterm's hidden textarea.
  function bufferKeyData(event) {
    if (!event || event.isComposing || event.metaKey || event.altKey) {
      return '';
    }
    if (event.ctrlKey) {
      var controls = {
        a: '\u0001',
        b: '\u0002',
        d: '\u0004',
        e: '\u0005',
        f: '\u0006',
        k: '\u000b',
        u: '\u0015',
        w: '\u0017',
        y: '\u0019'
      };
      return controls[String(event.key || '').toLowerCase()] || '';
    }
    switch (event.key) {
      case 'Enter':
        return '\r';
      case 'Backspace':
        return '\u007f';
      case 'Delete':
        return '\u001b[3~';
      case 'ArrowLeft':
        return '\u001b[D';
      case 'ArrowRight':
        return '\u001b[C';
      case 'Home':
        return '\u001b[H';
      case 'End':
        return '\u001b[F';
      default:
        return event.key && event.key.length === 1 ? event.key : '';
    }
  }

  // Send data to the PTY. Voice calls this directly for Buffer-off dictation so
  // the emit/submit path cannot re-enter the Buffer branch when the mode has
  // changed. A key must follow the server-side copy-mode cancel, so pending
  // scroll is dropped before any input frame. Returns false only when a raw
  // action could not be sent on the open socket.
  function sendPtyData(data) {
    cancelPendingScroll();
    if (!data) {
      return true;
    }
    // Anything with a control byte (including \r, \t, \u007f, and escape
    // sequences) is an action, not text. Keep ordering by flushing first.
    if (/[\x00-\x1f\x7f]/.test(data)) {
      flushInput();
      return sendRaw(data);
    }
    inputBuffer += data;
    if (inputBuffer.length >= BATCH_MAX_CHARS) {
      flushInput();
      return true;
    }
    if (!inputTimer) {
      inputTimer = window.setTimeout(flushInput, BATCH_WINDOW_MS);
    }
    return true;
  }

  function sendInput(data) {
    if (fullBuffer) {
      // Cancel before the local edit for the same reason as the PTY path: a
      // pending scroll frame must not be applied after the key is handled.
      cancelPendingScroll();
      handleFullBufferInput(data);
      return;
    }
    sendPtyData(data);
  }

  function clearInput() {
    sendInput(CLEAR_LINE_MACRO);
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

  // voice.js forwards structured OpenCode prompt open/close frames. The map is
  // bounded and ordered by open time; the newest active prompt owns dictation.
  function applyVoicePrompt(frame) {
    if (!frame || typeof frame !== 'object') {
      return;
    }
    if (frame.kind !== 'form' && frame.kind !== 'permission') {
      return;
    }
    if (typeof frame.id !== 'string' || !frame.id ||
      typeof frame.sessionID !== 'string' || !frame.sessionID) {
      return;
    }
    if (frame.action === 'open') {
      removeOpenCodePrompt(frame.kind, frame.id);
      if (openCodePrompts.length >= MAX_OPEN_CODE_PROMPTS) {
        openCodePrompts.shift();
      }
      openCodePrompts.push(frame);
      return;
    }
    if (frame.action !== 'closed') {
      return;
    }
    removeOpenCodePrompt(frame.kind, frame.id);
    if (!promptDismiss || promptDismiss.kind !== frame.kind || promptDismiss.id !== frame.id) {
      return;
    }
    var pending = promptDismiss;
    promptDismiss = null;
    if (pending.timer) {
      window.clearTimeout(pending.timer);
    }
    for (var index = 0; index < pending.segments.length; index += 1) {
      sendDictation(pending.segments[index].transcript, pending.segments[index].lang);
    }
  }

  function clearVoicePrompt() {
    openCodePrompts = [];
    if (!promptDismiss) {
      return;
    }
    var pending = promptDismiss;
    promptDismiss = null;
    if (pending.timer) {
      window.clearTimeout(pending.timer);
    }
    if (pending.segments.length > 0) {
      showTerminalStatus('OpenCode prompt state cleared — held dictation was not sent.', true);
    }
  }

  function startPromptDismiss(prompt) {
    promptDismiss = {
      kind: prompt.kind,
      id: prompt.id,
      segments: [],
      timer: 0
    };
    promptDismiss.timer = window.setTimeout(function () {
      if (!promptDismiss) {
        return;
      }
      promptDismiss = null;
      showTerminalStatus('The OpenCode prompt did not close — dictated text was not sent.', true);
    }, PROMPT_DISMISS_TIMEOUT_MS);
  }

  // Dictation entry point. clientLogic.dictationAction owns sanitization,
  // punctuation, routing, and the spacing decision; this function only performs
  // effects. Prompt routing dismisses a form once and waits for its close event
  // before delivering the held transcript through the normal composer path;
  // permission prompts hold dictation without sending keys.
  function sendDictation(transcript, lang) {
    var activePrompt = activeOpenCodePrompt();
    var promptPlan = clientLogic.promptRoute(activePrompt, {
      opencode: paneOpenCode && paneAlternate,
      buffer: fullBuffer
    });
    if (promptPlan === 'hold-permission') {
      showTerminalStatus('OpenCode permission prompt is open — choose with keys.', true);
      return;
    }
    if (promptPlan === 'dismiss-form') {
      if (!promptDismiss) {
        if (!sendPtyData('\u001b')) {
          showTerminalStatus('Could not dismiss the OpenCode prompt.', true);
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
    var decision = clientLogic.dictationAction(
      transcript, bufferText, fullBuffer, FULL_BUFFER_MAX_CHARS, lang,
      { opencode: paneOpenCode && paneAlternate, skills: dictationSkills });
    switch (decision.action) {
      case 'clear':
        clearInput();
        return;
      case 'emit':
        // Off mode: each finalized segment is sent immediately without Enter.
        sendPtyData(decision.text);
        return;
      case 'buffer':
        bufferCursor = bufferText.length;
        handleFullBufferInput(decision.data);
        return;
      case 'submit':
        if (decision.target === 'pty') {
          // Off mode: the segment is emitted immediately, then one Enter.
          sendPtyData(decision.text);
          sendPtyData('\r');
          return;
        }
        bufferCursor = bufferText.length;
        handleFullBufferInput(decision.text + '\r');
        return;
      case 'limit':
        renderBufferView(decision.submit
          ? 'Buffer nearly full — the submit was not applied and nothing was added; press Enter or the arrow to send.'
          : 'Buffer nearly full — the dictated text was not added.');
        return;
      default:
        return;
    }
  }

  function updateFullBufferUi() {
    if (bufferPanel) {
      bufferPanel.hidden = !fullBuffer;
    }
    if (bufferToggle) {
      bufferToggle.setAttribute('aria-pressed', fullBuffer ? 'true' : 'false');
      bufferToggle.setAttribute('aria-expanded', fullBuffer ? 'true' : 'false');
      bufferToggle.title = fullBuffer
        ? 'Buffer on: ^A/^E/^B/^F move, ^K/^U/^W cut, ^Y yanks, Enter sends, → sends without a newline'
        : 'Coalesce typed text for 100 ms; tap to collect typed and dictated text in a buffer';
    }
    renderBufferView();
  }

  function setFullBuffer(value) {
    if (value === fullBuffer) {
      updateFullBufferUi();
      return;
    }
    // Flush the short window before changing modes. Leaving manually sends the
    // visible box so typed text is not silently lost.
    flushInput();
    if (!value && bufferText && !sendBufferedFrame()) {
      return;
    }
    fullBuffer = value;
    writePreference('rd-full-buffer', value ? '1' : '0');
    updateFullBufferUi();
  }

  if (bufferToggle) {
    updateFullBufferUi();
    bufferToggle.addEventListener('click', function () {
      setFullBuffer(!fullBuffer);
      term.focus();
    });
  }
  if (bufferSend) {
    bufferSend.addEventListener('click', function () {
      // The arrow sends and clears the box but leaves Buffer armed; the toggle
      // is the only way to turn the mode off.
      sendBufferedFrame();
      term.focus();
    });
  }
  if (bufferView) {
    bufferView.addEventListener('keydown', function (event) {
      if (!fullBuffer) {
        return;
      }
      var data = bufferKeyData(event);
      if (!data) {
        return;
      }
      event.preventDefault();
      handleFullBufferInput(data);
    });
    bufferView.addEventListener('paste', function (event) {
      if (!fullBuffer) {
        return;
      }
      event.preventDefault();
      event.stopPropagation();
      var text = event.clipboardData && event.clipboardData.getData('text/plain');
      if (text) {
        insertPastedText(text);
      }
    });
  }

  function sendControl(payload) {
    if (socket && socket.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify(payload));
      return true;
    }
    return false;
  }

  function transformInput(data) {
    if (ctrlLatched && data.length === 1) {
      var code = data.toUpperCase().charCodeAt(0);
      if (code >= 64 && code <= 95) {
        setCtrl(false);
        return String.fromCharCode(code - 64);
      }
    }
    if (altLatched && data.length > 0) {
      setAlt(false);
      return '\u001b' + data;
    }
    return data;
  }

  function setCtrl(value) {
    ctrlLatched = value;
    var button = document.querySelector('[data-action="ctrl"]');
    if (button) {
      button.setAttribute('aria-pressed', value ? 'true' : 'false');
      button.classList.toggle('latched', value);
    }
  }

  function setAlt(value) {
    altLatched = value;
    var button = document.querySelector('[data-action="alt"]');
    if (button) {
      button.setAttribute('aria-pressed', value ? 'true' : 'false');
      button.classList.toggle('latched', value);
    }
  }

  function sendResize() {
    if (!socket || socket.readyState !== WebSocket.OPEN) {
      return;
    }
    if (term.cols < 1 || term.rows < 1) {
      return;
    }
    sendControl({ type: 'resize', cols: term.cols, rows: term.rows });
  }

  function updateAppHeight() {
    if (window.visualViewport) {
      document.documentElement.style.setProperty('--app-height', Math.round(window.visualViewport.height) + 'px');
    }
  }

  function fit() {
    try {
      fitAddon.fit();
    } catch (error) {
      // The element can be hidden during rotation; the next resize retries.
    }
    sendResize();
  }

  function backoffDelay() {
    var base = Math.min(15000, 1000 * Math.pow(2, Math.min(reconnectAttempt, 4)));
    return Math.round(base * (0.7 + Math.random() * 0.6));
  }

  function scheduleReconnect(delay) {
    if (reconnectTimer) {
      return;
    }
    reconnectTimer = window.setTimeout(function () {
      reconnectTimer = null;
      connect();
    }, delay);
  }

  // Drop the current socket without letting its close handler show a stale
  // overlay, then connect a fresh one. Used by the watchdog and on resume.
  function reconnectNow() {
    if (document.hidden) {
      return;
    }
    // Drop queued scroll before the socket goes away; the server close path
    // also cleans copy mode independently.
    cancelPendingScroll();
    sendScrollEnd();
    if (reconnectTimer) {
      window.clearTimeout(reconnectTimer);
      reconnectTimer = null;
    }
    var previous = socket;
    socket = null;
    if (previous) {
      previous.onopen = null;
      previous.onmessage = null;
      previous.onerror = null;
      previous.onclose = null;
      try {
        previous.close();
      } catch (error) {
        // The transport is already gone.
      }
    }
    connect();
  }

  // Ask the server whether the session is still valid. Resolve performs the
  // normal server-side touch, so a 200 also slides the idle window for the
  // retried upgrade. Only a real 401/403 sends the browser to /login; a 5xx or
  // a network error keeps retrying with backoff.
  function probeSession(retry) {
    if (probing) {
      return;
    }
    probing = true;
    var controller = typeof window.AbortController === 'function' ? new AbortController() : null;
    var timer = controller ? window.setTimeout(function () {
      controller.abort();
    }, 10000) : 0;
    function finish() {
      if (timer) {
        window.clearTimeout(timer);
        timer = 0;
      }
      probing = false;
    }
    window.fetch('/api/session/status', {
      credentials: 'same-origin',
      cache: 'no-store',
      headers: { 'Accept': 'application/json' },
      signal: controller ? controller.signal : undefined
    }).then(function (response) {
      finish();
      if (response.status === 401 || response.status === 403) {
        window.location.href = '/login';
        return;
      }
      if (retry) {
        scheduleReconnect(backoffDelay());
      }
    }).catch(function () {
      finish();
      if (retry) {
        scheduleReconnect(backoffDelay());
      }
    });
  }

  // A reconnect keeps the same hidden textarea. If the transport dropped
  // mid-composition, the browser can still hold that value and replay it as
  // input once typing resumes. Clear the transport state, but keep the
  // user-visible full-buffer box so a message typed offline can still be sent.
  function clearInputResidue() {
    clearTransportInput();
  }

  function startWatchdog() {
    if (watchdogTimer) {
      return;
    }
    watchdogTimer = window.setInterval(function () {
      if (document.hidden || !socket) {
        return;
      }
      if (socket.readyState === WebSocket.OPEN && Date.now() - lastInbound > STALE_AFTER_MS) {
        setStatus('offline');
        reconnectNow();
      }
    }, WATCHDOG_INTERVAL_MS);
  }

  function connect() {
    if (socket && (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING)) {
      return;
    }
    var proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    var url = proto + '//' + window.location.host + '/ws?cols=' + term.cols + '&rows=' + term.rows;
    setStatus('connecting');
    showOverlay('Connecting…', false, false);
    var current = new WebSocket(url);
    current.binaryType = 'arraybuffer';
    socket = current;

    current.onopen = function () {
      reconnectAttempt = 0;
      lastInbound = Date.now();
      paneOpenCode = false;
      setStatus('online');
      // The overlay stays until ready: the pane mode decides the shell inset
      // and whether wheel input belongs to xterm or the server.
      armReadyTimeout();
      cancelPendingScroll();
      fit();
      clearInputResidue();
      term.focus();
      if (window.RemoteDev.voiceResume) {
        window.RemoteDev.voiceResume();
      }
    };

    current.onmessage = function (event) {
      lastInbound = Date.now();
      if (typeof event.data === 'string') {
        handleControlMessage(event.data);
        return;
      }
      term.write(new Uint8Array(event.data));
    };

    current.onerror = function () {
      setStatus('offline');
    };

    current.onclose = function (event) {
      if (socket === current) {
        socket = null;
      }
      paneOpenCode = false;
      clearReadyTimeout();
      cancelPendingScroll();
      clearInputResidue();
      setStatus('offline');
      var outcome = clientLogic.closeOutcome(event.code, reconnectAttempt, MAX_HANDSHAKE_RETRIES);
      reconnectAttempt = outcome.attempt;
      showOverlay(outcome.text, outcome.showReconnect, outcome.showReset, outcome.reconnectLabel);
      if (outcome.takeover && window.RemoteDev.voiceTakeover) {
        window.RemoteDev.voiceTakeover();
      }
      if (outcome.login) {
        window.setTimeout(function () {
          window.location.href = '/login';
        }, 1500);
        return;
      }
      if (outcome.probe) {
        // The upgrade failed often enough that the session may be gone.
        // Probe once; Resolve refreshes if possible, and only a 401/403
        // navigates. Never navigate on a transport failure alone.
        probeSession(true);
        return;
      }
      if (outcome.schedule) {
        scheduleReconnect(backoffDelay());
      }
    };
  }

  function handleControlMessage(raw) {
    var message;
    try {
      message = JSON.parse(raw);
    } catch (error) {
      return;
    }
    if (!message || typeof message.type !== 'string') {
      return;
    }
    if (message.type === 'ready') {
      clearReadyTimeout();
      applyPaneState(message);
      hideOverlay();
      fitIfDimensionsChanged();
    } else if (message.type === 'pane') {
      applyPaneState(message);
    } else if (message.type === 'error') {
      if (message.code === 'copy_mode_cancel_failed') {
        showTerminalStatus(String(message.message || 'Terminal input is paused until reconnect.'), true);
      } else {
        term.write('\r\n\u001b[31m' + String(message.message || 'terminal error') + '\u001b[0m\r\n');
      }
    } else if (message.type === 'exit') {
      clearReadyTimeout();
      setStatus('offline');
      showOverlay('The shell session ended. Reconnect to attach again.', true, true);
    }
  }

  term.onData(function (data) {
    // Terminal replies are protocol traffic, not user text. Forward them even
    // in Buffer mode so the TUI still receives OSC/theme answers.
    if (clientLogic.isTerminalReply(data)) {
      flushInput();
      sendRaw(data);
      return;
    }
    sendInput(transformInput(data));
  });

  window.addEventListener('resize', function () {
    updateAppHeight();
    window.requestAnimationFrame(fit);
  });

  // Do not leave printable input sitting in the buffer when the page loses
  // focus or the socket is about to be rebuilt.
  window.addEventListener('blur', flushInput);

  if (window.visualViewport) {
    var viewportTimer = null;
    var onViewportChange = function () {
      updateAppHeight();
      if (viewportTimer) {
        window.clearTimeout(viewportTimer);
      }
      viewportTimer = window.setTimeout(function () {
        viewportTimer = null;
        fit();
        term.scrollToBottom();
      }, 120);
    };
    window.visualViewport.addEventListener('resize', onViewportChange);
    window.visualViewport.addEventListener('scroll', onViewportChange);
  }

  if (reconnectButton) {
    reconnectButton.addEventListener('click', function () {
      connect();
    });
  }

  function resetSession() {
    if (!window.confirm('Reset the tmux session? Running commands in it will end.')) {
      return;
    }
    cancelPendingScroll();
    sendScrollEnd();
    fetch('/api/session/reset', {
      method: 'POST',
      headers: { 'X-CSRF-Token': csrf, 'Content-Type': 'application/json' },
      body: '{}',
      credentials: 'same-origin'
    }).then(function (response) {
      if (!response.ok) {
        throw new Error('reset failed');
      }
      if (socket) {
        socket.close();
      }
      hideOverlay();
      window.setTimeout(connect, 500);
    }).catch(function () {
      showOverlay('Could not reset the session.', true, true);
    });
  }

  if (killButton) {
    killButton.addEventListener('click', resetSession);
  }
  if (resetButton) {
    resetButton.addEventListener('click', resetSession);
  }

  var tabsBusy = false;
  var tabsRequest = 0;

  function setTabsStatus(message) {
    if (!tabsStatus) {
      return;
    }
    tabsStatus.textContent = message || '';
    tabsStatus.hidden = !message;
  }

  function setTabsBusy(busy) {
    tabsBusy = busy;
    if (!tabsList) {
      return;
    }
    var buttons = tabsList.querySelectorAll('button');
    for (var index = 0; index < buttons.length; index += 1) {
      buttons[index].disabled = busy;
    }
  }

  function renderTabs(tabs) {
    if (!tabsList || !tabsPanel || tabsPanel.hidden) {
      return;
    }
    tabsList.textContent = '';
    var focusTarget = null;
    var firstButton = null;
    for (var index = 0; index < tabs.length; index += 1) {
      var tab = tabs[index];
      if (!tab || typeof tab.index !== 'number' || typeof tab.id !== 'string') {
        continue;
      }
      var button = document.createElement('button');
      button.type = 'button';
      button.className = 'tab-button';
      button.textContent = String(tab.index);
      button.dataset.tabId = tab.id;
      var label = 'Tab ' + tab.index;
      if (tab.name) {
        label += ': ' + tab.name;
      }
      button.setAttribute('aria-label', label);
      button.title = label;
      if (tab.active) {
        button.setAttribute('aria-current', 'true');
        focusTarget = button;
      }
      if (!firstButton) {
        firstButton = button;
      }
      tabsList.appendChild(button);
    }
    var add = document.createElement('button');
    add.type = 'button';
    add.className = 'tab-button tab-add';
    add.textContent = '+';
    add.dataset.tabAction = 'new';
    add.setAttribute('aria-label', 'New tab');
    add.title = 'New tab';
    tabsList.appendChild(add);
    if (!focusTarget) {
      focusTarget = firstButton || add;
    }
    focusTarget.focus();
  }

  function loadTabs() {
    // A newer open or refresh supersedes an older fetch. Ignore stale
    // responses and let only the latest request clear the busy state.
    var request = ++tabsRequest;
    setTabsBusy(true);
    return fetch('/api/tabs', {
      credentials: 'same-origin',
      headers: { 'Accept': 'application/json' }
    }).then(function (response) {
      if (response.status === 401 || response.status === 403) {
        window.location.href = '/login';
        throw new Error('unauthenticated');
      }
      if (!response.ok) {
        throw new Error('tabs unavailable');
      }
      return response.json();
    }).then(function (payload) {
      if (request !== tabsRequest || !tabsPanel || tabsPanel.hidden) {
        return;
      }
      var tabs = payload && Array.isArray(payload.tabs) ? payload.tabs : [];
      renderTabs(tabs);
    }).catch(function (error) {
      if (error && error.message === 'unauthenticated') {
        return;
      }
      if (request !== tabsRequest) {
        return;
      }
      if (tabsList) {
        tabsList.textContent = '';
      }
      setTabsStatus('Tabs are unavailable.');
    }).finally(function () {
      if (request === tabsRequest) {
        setTabsBusy(false);
      }
    });
  }

  function setTabsOpen(open) {
    if (!tabsPanel || !tabsToggle) {
      return;
    }
    tabsPanel.hidden = !open;
    tabsToggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (open) {
      setTabsStatus('');
      loadTabs();
      return;
    }
    setTabsStatus('');
  }

  function postTabAction(path, body) {
    return fetch(path, {
      method: 'POST',
      headers: { 'X-CSRF-Token': csrf, 'Content-Type': 'application/json' },
      body: JSON.stringify(body || {}),
      credentials: 'same-origin'
    });
  }

  function runTabAction(path, body, failureMessage) {
    if (tabsBusy) {
      return;
    }
    // A tab switch changes the pane the PTY displays. Drop queued scroll and
    // ask the server to leave the old pane's copy mode before the HTTP request;
    // the server also serializes and bumps the pane epoch. The OpenCode gate
    // stays false until the new pane is confirmed.
    cancelPendingScroll();
    sendScrollEnd();
    paneOpenCode = false;
    setTabsBusy(true);
    setTabsStatus('');
    postTabAction(path, body).then(function (response) {
      if (response.status === 401 || response.status === 403) {
        window.location.href = '/login';
        throw new Error('unauthenticated');
      }
      if (response.status === 404) {
        setTabsStatus('That tab no longer exists.');
        return loadTabs();
      }
      if (!response.ok) {
        throw new Error('tabs unavailable');
      }
      if (tabsPanel && !tabsPanel.hidden) {
        setTabsOpen(false);
        term.focus();
      }
    }).catch(function (error) {
      if (error && error.message === 'unauthenticated') {
        return;
      }
      setTabsStatus(failureMessage || 'Could not switch tabs.');
    }).finally(function () {
      setTabsBusy(false);
    });
  }

  if (tabsToggle && tabsPanel) {
    tabsToggle.addEventListener('click', function () {
      setTabsOpen(tabsPanel.hidden);
    });
  }
  if (tabsList) {
    tabsList.addEventListener('click', function (event) {
      var button = event.target.closest('button');
      if (!button || tabsBusy) {
        return;
      }
      if (button.dataset.tabAction === 'new') {
        runTabAction('/api/tabs/new', {}, 'Could not create tab.');
        return;
      }
      if (button.dataset.tabId) {
        runTabAction('/api/tabs/select', { id: button.dataset.tabId });
      }
    });
  }
  document.addEventListener('pointerdown', function (event) {
    if (!tabsPanel || tabsPanel.hidden) {
      return;
    }
    if (tabsPanel.contains(event.target) || (tabsToggle && tabsToggle.contains(event.target))) {
      return;
    }
    setTabsOpen(false);
    if (tabsToggle) {
      tabsToggle.focus();
    }
  });
  document.addEventListener('keydown', function (event) {
    if (event.key !== 'Escape' || !tabsPanel || tabsPanel.hidden) {
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    setTabsOpen(false);
    if (tabsToggle) {
      tabsToggle.focus();
    }
  }, true);

  window.RemoteDev = window.RemoteDev || {};
  window.RemoteDev.term = term;
  window.RemoteDev.refitTerminal = fitIfDimensionsChanged;
  window.RemoteDev.sendRaw = sendRaw;
  window.RemoteDev.sendInput = sendInput;
  window.RemoteDev.sendKey = sendKey;
  window.RemoteDev.clearInput = clearInput;
  window.RemoteDev.pasteText = pasteRemote;
  window.RemoteDev.sendDictation = sendDictation;
  window.RemoteDev.applyVoicePrompt = applyVoicePrompt;
  window.RemoteDev.clearVoicePrompt = clearVoicePrompt;
  window.RemoteDev.refreshDictationSkills = requestDictationSkills;
  window.RemoteDev.scrollLines = queueScroll;
  window.RemoteDev.scrollMode = scrollMode;
  window.RemoteDev.showTerminalStatus = showTerminalStatus;
  window.RemoteDev.sentCount = function () {
    return sentCount;
  };
  window.RemoteDev.setCtrl = setCtrl;
  window.RemoteDev.setAlt = setAlt;
  window.RemoteDev.setFontSize = function (size) {
    var clamped = Math.max(10, Math.min(24, size));
    term.options.fontSize = clamped;
    writePreference('rd-font-size', String(clamped));
    fit();
  };
  window.RemoteDev.getFontSize = function () {
    return term.options.fontSize;
  };

  // A backgrounded mobile tab can keep the WebSocket object "open" after the
  // transport died and never deliver onclose. On resume, rebuild a socket that
  // has gone stale instead of leaving a dead terminal on screen.
  document.addEventListener('visibilitychange', function () {
    if (document.hidden) {
      flushInput();
      return;
    }
    if (!socket || socket.readyState !== WebSocket.OPEN || Date.now() - lastInbound > STALE_AFTER_MS) {
      reconnectNow();
    } else if (paneOpenCode) {
      // A catalog refresh while OpenCode stayed active is cheap and bounded;
      // the socket is healthy, so the pane state is still trusted.
      requestDictationSkills();
    }
  });

  window.addEventListener('online', function () {
    if (!socket || (socket.readyState !== WebSocket.OPEN && socket.readyState !== WebSocket.CONNECTING)) {
      reconnectNow();
    }
  });

  startWatchdog();
  updateAppHeight();
  fit();
  connect();
})();
