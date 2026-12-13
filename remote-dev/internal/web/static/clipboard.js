// Shared clipboard implementation for the terminal page. Loaded before
// app.js and mobile.js so the topbar Select/Copy controls, the keybar, and the
// desktop selection path all use one copy path. Returns a Promise<boolean> so
// callers can report success or failure instead of claiming success blindly.
(function () {
  'use strict';

  var RemoteDev = window.RemoteDev = window.RemoteDev || {};

  function rememberFocus() {
    var active = document.activeElement;
    var range = null;
    if (active && active !== document.body && typeof active.selectionStart === 'number') {
      range = { start: active.selectionStart, end: active.selectionEnd };
    }
    return { active: active, range: range };
  }

  function restoreFocus(remembered) {
    if (!remembered || !remembered.active || typeof remembered.active.focus !== 'function') {
      return;
    }
    if (document.activeElement === remembered.active) {
      return;
    }
    remembered.active.focus();
    if (remembered.range && typeof remembered.active.setSelectionRange === 'function') {
      try {
        remembered.active.setSelectionRange(remembered.range.start, remembered.range.end);
      } catch (error) {
        // Some input types reject selection ranges; focus is still restored.
      }
    }
  }

  // execCommand fallback for insecure contexts, older browsers, and a rejected
  // clipboard promise. A <textarea> is used because it is selectable on iOS.
  function fallbackCopy(text) {
    return new Promise(function (resolve) {
      if (typeof document.execCommand !== 'function') {
        resolve(false);
        return;
      }
      var remembered = rememberFocus();
      var area = document.createElement('textarea');
      area.value = text;
      area.setAttribute('readonly', 'readonly');
      area.setAttribute('aria-hidden', 'true');
      area.style.position = 'fixed';
      area.style.top = '-1000px';
      area.style.opacity = '0';
      document.body.appendChild(area);
      var copied = false;
      try {
        area.select();
        area.setSelectionRange(0, area.value.length);
        copied = document.execCommand('copy') === true;
      } catch (error) {
        copied = false;
      }
      document.body.removeChild(area);
      restoreFocus(remembered);
      resolve(copied);
    });
  }

  // Uses the async Clipboard API only in a secure context, falls back on a
  // synchronous throw or a rejected write, and never reports success before the
  // copy actually happened.
  function copyText(text) {
    if (typeof text !== 'string' || !text) {
      return Promise.resolve(false);
    }
    var remembered = rememberFocus();
    if (window.isSecureContext && navigator.clipboard &&
        typeof navigator.clipboard.writeText === 'function') {
      return navigator.clipboard.writeText(text).then(function () {
        restoreFocus(remembered);
        return true;
      }).catch(function () {
        return fallbackCopy(text);
      });
    }
    return fallbackCopy(text);
  }

  function copySelection(selection) {
    var text = typeof selection === 'string' ? selection : '';
    if (!text && RemoteDev.term && typeof RemoteDev.term.getSelection === 'function') {
      text = RemoteDev.term.getSelection();
    }
    return copyText(text);
  }

  RemoteDev.copyText = copyText;
  RemoteDev.fallbackCopy = fallbackCopy;
  RemoteDev.copySelection = copySelection;
})();
