(function () {
  'use strict';

  var body = document.body;
  if (!body || !body.classList.contains('terminal-body') || !window.RemoteDev) {
    return;
  }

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
    'ctrl-d': '\u0004',
    'tmux': '\u0002'
  };

  var keybar = document.getElementById('keybar');
  var keybarToggle = document.getElementById('keybar-toggle');
  var terminalElement = document.getElementById('terminal');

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

  function focusTerminal() {
    if (window.RemoteDev.term) {
      window.RemoteDev.term.focus();
    }
  }

  function copyText(text) {
    if (!text) {
      return;
    }
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).catch(function () {
        fallbackCopy(text);
      });
      return;
    }
    fallbackCopy(text);
  }

  function fallbackCopy(text) {
    var area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', 'readonly');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    try {
      document.execCommand('copy');
    } catch (error) {
      window.alert('Copy is not available in this browser.');
    }
    document.body.removeChild(area);
  }

  function routePaste(text) {
    if (!text) {
      return;
    }
    if (typeof window.RemoteDev.pasteText === 'function') {
      window.RemoteDev.pasteText(text);
    } else {
      window.RemoteDev.sendInput(text);
    }
    focusTerminal();
  }

  function pasteText() {
    if (navigator.clipboard && navigator.clipboard.readText) {
      navigator.clipboard.readText().then(function (text) {
        routePaste(text);
      }).catch(function () {
        promptPaste();
      });
      return;
    }
    promptPaste();
  }

  function promptPaste() {
    var text = window.prompt('Paste text to send to the terminal:');
    routePaste(text);
  }

  function copySelection() {
    var selection = window.RemoteDev.term.getSelection();
    if (!selection) {
      window.alert('Select text in the terminal first, then tap Copy.');
      return;
    }
    copyText(selection);
  }

  function setKeybarVisible(visible) {
    body.classList.toggle('keybar-hidden', !visible);
    if (keybarToggle) {
      keybarToggle.setAttribute('aria-pressed', visible ? 'true' : 'false');
    }
  }

  if (keybar) {
    keybar.addEventListener('click', function (event) {
      var button = event.target.closest('button');
      if (!button) {
        return;
      }
      var action = button.dataset.action;
      if (action === 'ctrl') {
        window.RemoteDev.setCtrl(button.getAttribute('aria-pressed') !== 'true');
        return;
      }
      if (action === 'alt') {
        window.RemoteDev.setAlt(button.getAttribute('aria-pressed') !== 'true');
        return;
      }
      if (action === 'paste') {
        pasteText();
        return;
      }
      if (action === 'copy') {
        copySelection();
        return;
      }
      if (action === 'keyboard') {
        if (document.activeElement === window.RemoteDev.term.textarea) {
          window.RemoteDev.term.blur();
        } else {
          focusTerminal();
        }
        return;
      }
      if (action === 'font-up') {
        window.RemoteDev.setFontSize(window.RemoteDev.getFontSize() + 1);
        return;
      }
      if (action === 'font-down') {
        window.RemoteDev.setFontSize(window.RemoteDev.getFontSize() - 1);
        return;
      }
      var key = button.dataset.key;
      if (key && keySequences[key]) {
        window.RemoteDev.setCtrl(false);
        window.RemoteDev.setAlt(false);
        if (typeof window.RemoteDev.sendKey === 'function') {
          window.RemoteDev.sendKey(keySequences[key]);
        } else {
          window.RemoteDev.sendInput(keySequences[key]);
        }
        focusTerminal();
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
  var touchOnly = window.matchMedia('(hover: none), (pointer: coarse)').matches;
  if (touchOnly) {
    var copyButton = document.querySelector('[data-action="copy"]');
    if (copyButton) {
      copyButton.style.display = 'none';
    }
  }

  // One-finger touch scrolling for the TUI. Long-press selection is disabled
  // on touch (see above); the gesture only translates vertical drags to wheel
  // events.
  if (terminalElement) {
    var startX = 0;
    var startY = 0;
    var lastY = 0;
    var scrollActive = false;
    var scrollPixels = 0;
    var scrollFrame = null;
    var SCROLL_THRESHOLD = 8;
    var SCROLL_STEP = 24;
    var MAX_LINES_PER_FRAME = 3;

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
      return typeof window.RemoteDev.sentCount === 'function' ? window.RemoteDev.sentCount() : 0;
    }

    function emitWheel(lines) {
      var term = window.RemoteDev.term;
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
        window.RemoteDev.sendRaw('\u001b[<' + (lines > 0 ? 65 : 64) + ';' + target.col + ';' + target.row + 'M');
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
      emitWheel(lines);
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
        scrollActive = false;
        scrollPixels = 0;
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
        scrollActive = false;
        scrollPixels = 0;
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
      lastY = touch.clientY;
      scheduleScroll();
    }, { passive: false });

    terminalElement.addEventListener('touchend', function () {
      scrollActive = false;
      scrollPixels = 0;
    }, { passive: true });

    terminalElement.addEventListener('touchcancel', function () {
      scrollActive = false;
      scrollPixels = 0;
    }, { passive: true });
  }
})();
