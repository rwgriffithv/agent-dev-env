(function () {
  'use strict';

  var body = document.body;
  if (!body || !body.classList.contains('terminal-body') || !window.RemoteDev) {
    return;
  }

  var RemoteDev = window.RemoteDev;
  var clientLogic = RemoteDev.logic;

  var keySequences = {
    'esc': '\u001b',
    'tab': '\t',
    'shift-tab': '\u001b[Z',
    'left': '\u001b[D',
    'down': '\u001b[B',
    'up': '\u001b[A',
    'right': '\u001b[C',
    'home': '\u001b[H',
    'end': '\u001b[F',
    'pgup': '\u001b[5~',
    'pgdn': '\u001b[6~',
    'ctrl-c': '\u0003',
    'ctrl-d': '\u0004'
  };

  var keybar = document.getElementById('keybar');
  var keybarToggle = document.getElementById('keybar-toggle');
  var terminalElement = document.getElementById('terminal');
  var touchOnly = window.matchMedia('(hover: none), (pointer: coarse)').matches;

  // Storage is best-effort; a private mode or storage policy can throw.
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
      // Preference is not durable in this browser.
    }
  }

  function showStatus(message, isError) {
    if (typeof RemoteDev.showTerminalStatus === 'function') {
      RemoteDev.showTerminalStatus(message, isError);
    }
  }

  function focusTerminal() {
    if (RemoteDev.term) {
      RemoteDev.term.focus();
    }
  }

  // Chrome reports pointerType on click events; keyboard activation sends a
  // click with detail 0 and no pointerType. Fall back to the primary pointer
  // media query only for pointer-less clicks that look like taps.
  function isTouchPointer(event) {
    if (!event) {
      return false;
    }
    if (event.pointerType) {
      return event.pointerType !== 'mouse';
    }
    if (event.type === 'click' && event.detail === 0) {
      return false;
    }
    return touchOnly;
  }

  // Touch key-bar taps preserve the current terminal focus/keyboard state.
  // Desktop and keyboard activation still return focus to the terminal.
  function focusTerminalAfterPointer(touch) {
    if (!touch) {
      focusTerminal();
    }
  }

  // Clipboard is owned by clipboard.js, which loads before this module and
  // installs RemoteDev.copySelection. The keybar and the desktop controls
  // therefore use one implementation.
  function copySelection(touch) {
    var term = RemoteDev.term;
    var selection = term && typeof term.getSelection === 'function' ? term.getSelection() : '';
    if (!selection) {
      window.alert('Select text in the terminal first, then tap Copy.');
      return;
    }
    var copy = RemoteDev.copySelection;
    if (typeof copy !== 'function') {
      showStatus('Copy failed — the clipboard is unavailable.', true);
      return;
    }
    Promise.resolve(copy(selection)).then(function (ok) {
      showStatus(ok ? 'Copied selection.' : 'Copy failed — the clipboard is unavailable.', !ok);
      focusTerminalAfterPointer(touch);
    }).catch(function () {
      showStatus('Copy failed — the clipboard is unavailable.', true);
      focusTerminalAfterPointer(touch);
    });
  }

  function promptPaste() {
    var text = window.prompt('Paste text to send to the terminal:');
    if (text && typeof RemoteDev.pasteText === 'function') {
      RemoteDev.pasteText(text);
    }
    focusTerminal();
  }

  // iOS Safari can require a user-gesture read. Prompt as the fallback so the
  // keybar Paste action never becomes a no-op.
  function pasteText(touch) {
    if (typeof RemoteDev.pasteText !== 'function') {
      focusTerminalAfterPointer(touch);
      return;
    }
    if (navigator.clipboard && typeof navigator.clipboard.readText === 'function') {
      navigator.clipboard.readText().then(function (text) {
        if (text) {
          RemoteDev.pasteText(text);
        } else {
          promptPaste();
        }
      }).catch(function () {
        promptPaste();
      });
    } else {
      promptPaste();
    }
    focusTerminalAfterPointer(touch);
  }

  function setKeybarVisible(visible) {
    body.classList.toggle('keybar-hidden', !visible);
    if (keybarToggle) {
      keybarToggle.setAttribute('aria-pressed', visible ? 'true' : 'false');
    }
    if (typeof RemoteDev.refitTerminal === 'function') {
      RemoteDev.refitTerminal();
    }
  }

  if (keybar) {
    keybar.addEventListener('pointerdown', function (event) {
      if (isTouchPointer(event)) {
        event.preventDefault();
      }
    });
    keybar.addEventListener('click', function (event) {
      var button = event.target.closest('button');
      if (!button) {
        return;
      }
      var touch = isTouchPointer(event);
      var action = button.dataset.action;
      if (action === 'clear') {
        if (typeof RemoteDev.setCtrl === 'function') {
          RemoteDev.setCtrl(false);
        }
        if (typeof RemoteDev.setAlt === 'function') {
          RemoteDev.setAlt(false);
        }
        if (typeof RemoteDev.clearInput === 'function') {
          RemoteDev.clearInput();
        }
        focusTerminalAfterPointer(touch);
        return;
      }
      if (action === 'ctrl') {
        RemoteDev.setCtrl(button.getAttribute('aria-pressed') !== 'true');
        return;
      }
      if (action === 'alt') {
        RemoteDev.setAlt(button.getAttribute('aria-pressed') !== 'true');
        return;
      }
      if (action === 'paste') {
        pasteText(touch);
        return;
      }
      if (action === 'copy') {
        copySelection(touch);
        return;
      }
      if (action === 'keyboard') {
        if (document.activeElement === RemoteDev.term.textarea) {
          RemoteDev.term.blur();
        } else {
          focusTerminal();
        }
        return;
      }
      if (action === 'font-up') {
        RemoteDev.setFontSize(RemoteDev.getFontSize() + 1);
        return;
      }
      if (action === 'font-down') {
        RemoteDev.setFontSize(RemoteDev.getFontSize() - 1);
        return;
      }
      var key = button.dataset.key;
      if (key && keySequences[key]) {
        RemoteDev.setCtrl(false);
        RemoteDev.setAlt(false);
        RemoteDev.sendKey(keySequences[key]);
        focusTerminalAfterPointer(touch);
      }
    });
  }

  if (keybarToggle) {
    keybarToggle.addEventListener('click', function () {
      setKeybarVisible(body.classList.contains('keybar-hidden'));
    });
  }

  // Desktop: start with the key bar hidden; touch devices keep it visible.
  var finePointer = window.matchMedia('(hover: hover) and (pointer: fine)').matches;
  var storedKeybar = readPreference('rd-keybar');
  if (storedKeybar === 'hidden') {
    setKeybarVisible(false);
  } else if (storedKeybar === 'shown') {
    setKeybarVisible(true);
  } else {
    setKeybarVisible(!finePointer);
  }
  if (keybarToggle) {
    keybarToggle.addEventListener('click', function () {
      writePreference('rd-keybar', keybarToggle.getAttribute('aria-pressed') === 'true' ? 'shown' : 'hidden');
    });
  }

  // Touch long-press is not a selection gesture here. It fires xterm.js's
  // contextmenu path, which copies the selection into the hidden textarea;
  // Android can then re-commit that value as input. The Copy button has no
  // usable selection path on touch either, so keep both for mouse users only.
  if (touchOnly) {
    var copyButton = document.querySelector('[data-action="copy"]');
    if (copyButton) {
      copyButton.style.display = 'none';
    }
  }

  // Touch scrolling. In a shell the drag becomes a server-side tmux scroll;
  // in a TUI or mouse-tracking app it stays a synthetic wheel, byte-for-byte
  // unchanged. The closure state is cancellable from app.js through
  // RemoteDev.cancelMobileScroll (for input, tab, reset, reconnect, close).
  var SCROLL_THRESHOLD = 8;
  var SCROLL_STEP = 24;
  var MAX_LINES_PER_FRAME = 3;
  var MAX_SCROLL_PIXELS = SCROLL_STEP * 240;
  var startX = 0;
  var startY = 0;
  var lastY = 0;
  var scrollActive = false;
  var scrollPixels = 0;
  var scrollFrame = null;

  function clearScrollFrame() {
    if (scrollFrame) {
      window.cancelAnimationFrame(scrollFrame);
      scrollFrame = null;
    }
  }

  function resetTouchScroll() {
    scrollActive = false;
    scrollPixels = 0;
    clearScrollFrame();
  }

  function cancelMobileScroll() {
    resetTouchScroll();
  }
  RemoteDev.cancelMobileScroll = cancelMobileScroll;

  if (terminalElement) {
    // Some engines ignore deltaMode when a WheelEvent is constructed and always
    // treat deltaY as pixels. Probe once so the synthetic delta is still at
    // least one line in either interpretation.
    var lineDeltaMode = (function () {
      try {
        return new WheelEvent('wheel', { deltaMode: 1 }).deltaMode === 1;
      } catch (error) {
        return true;
      }
    })();

    // Route wheel input to the transcript area, not wherever the finger happens
    // to be. The OpenCode composer sits at the bottom and swallows wheel events,
    // so a downward drag (scroll back) would otherwise stop scrolling once the
    // finger reached the input box.
    function wheelTarget(term) {
      var cols = term.cols || 80;
      var rows = term.rows || 24;
      var col = Math.max(2, Math.min(cols - 1, Math.ceil(cols / 2)));
      var row = Math.max(2, Math.min(rows - 1, Math.floor(rows * 0.4)));
      return { col: col, row: row };
    }

    function wheelPoint(term, target) {
      var screen = term.element.querySelector('.xterm-screen') || term.element;
      var rect = screen.getBoundingClientRect();
      var cols = term.cols || 80;
      var rows = term.rows || 24;
      return {
        x: rect.left + (target.col - 0.5) * (rect.width / cols),
        y: rect.top + (target.row - 0.5) * (rect.height / rows)
      };
    }

    function mouseEventsActive(term) {
      return !!(term.element && term.element.classList.contains('enable-mouse-events'));
    }

    function sentFrames() {
      return RemoteDev.sentCount();
    }

    function emitWheel(lines) {
      var term = RemoteDev.term;
      if (!term || !term.element || typeof WheelEvent !== 'function') {
        return;
      }
      var target = wheelTarget(term);
      var point = wheelPoint(term, target);
      var before = sentFrames();
      term.element.dispatchEvent(new WheelEvent('wheel', {
        deltaY: lineDeltaMode ? lines : lines * 40,
        deltaMode: lineDeltaMode ? 1 : 0,
        clientX: point.x,
        clientY: point.y,
        bubbles: true,
        cancelable: true
      }));
      // If xterm.js did not turn the synthetic wheel into PTY input (for
      // example an engine that ignores the constructed delta mode), send the
      // SGR wheel sequence directly. Only do this while the application has
      // asked for mouse tracking, so a plain shell never receives mouse bytes.
      if (mouseEventsActive(term) && sentFrames() === before) {
        RemoteDev.sendRaw('\u001b[<' + (lines > 0 ? 65 : 64) + ';' + target.col + ';' + target.row + 'M');
      }
    }

    function flushScroll() {
      scrollFrame = null;
      var lines = Math.trunc(scrollPixels / SCROLL_STEP);
      if (lines === 0) {
        return;
      }
      lines = Math.max(-MAX_LINES_PER_FRAME, Math.min(MAX_LINES_PER_FRAME, lines));
      scrollPixels -= lines * SCROLL_STEP;
      if (typeof RemoteDev.scrollMode === 'function' &&
          RemoteDev.scrollMode() === 'shell' &&
          typeof RemoteDev.scrollLines === 'function' &&
          clientLogic) {
        RemoteDev.scrollLines(clientLogic.shellScrollLines(lines));
      } else {
        emitWheel(lines);
      }
      if (Math.abs(scrollPixels) >= SCROLL_STEP) {
        scheduleScroll();
      }
    }

    function scheduleScroll() {
      if (scrollFrame) {
        return;
      }
      scrollFrame = window.requestAnimationFrame(flushScroll);
    }

    terminalElement.addEventListener('touchstart', function (event) {
      if (event.touches.length !== 1) {
        resetTouchScroll();
        return;
      }
      startX = event.touches[0].clientX;
      startY = event.touches[0].clientY;
      lastY = startY;
      scrollActive = false;
      scrollPixels = 0;
    }, { passive: true });

    terminalElement.addEventListener('touchmove', function (event) {
      if (event.touches.length !== 1) {
        resetTouchScroll();
        return;
      }
      var touch = event.touches[0];
      var dx = Math.abs(touch.clientX - startX);
      var dy = Math.abs(touch.clientY - startY);
      if (!scrollActive) {
        if (dy > SCROLL_THRESHOLD && dy > dx) {
          scrollActive = true;
        } else {
          lastY = touch.clientY;
          return;
        }
      }
      event.preventDefault();
      scrollPixels += lastY - touch.clientY;
      if (scrollPixels > MAX_SCROLL_PIXELS) {
        scrollPixels = MAX_SCROLL_PIXELS;
      } else if (scrollPixels < -MAX_SCROLL_PIXELS) {
        scrollPixels = -MAX_SCROLL_PIXELS;
      }
      lastY = touch.clientY;
      scheduleScroll();
    }, { passive: false });

    terminalElement.addEventListener('touchend', function () {
      resetTouchScroll();
    }, { passive: true });

    terminalElement.addEventListener('touchcancel', function () {
      resetTouchScroll();
    }, { passive: true });
  }
})();
