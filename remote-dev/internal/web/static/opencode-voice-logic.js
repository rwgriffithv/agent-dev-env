(function () {
  'use strict';

  var RemoteDev = window.RemoteDev;
  if (!RemoteDev) {
    return;
  }
  var logic = RemoteDev.logic;
  if (!logic || typeof logic.sanitizeTranscript !== 'function' ||
    typeof logic.truncateCodePoints !== 'function') {
    return;
  }

  // OpenCode prompt speech and routing helpers. Prompt frames are structured
  // events from the read-only voice relay; these pure helpers validate them,
  // strip controls, bound their size, and decide whether dictation belongs to
  // the composer or must be held for a permission prompt.
  var MAX_PROMPT_FIELDS = 16;
  var MAX_PROMPT_OPTIONS = 24;
  var MAX_PROMPT_FIELD_CHARS = 500;
  var MAX_PROMPT_SPEECH_CHARS = 4000;

  // Escape a literal for use inside a RegExp. Skill IDs come from the
  // same-origin catalog, but a malformed payload must not compile a hostile
  // pattern.
  function escapeRegExp(value) {
    return String(value).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  }

  // Parse the authenticated /api/skills payload. Returns null for a malformed
  // shape (treated as a failed refresh) and [] for a valid empty catalog.
  function skillCatalogFromPayload(payload) {
    if (!payload || typeof payload !== 'object' || !Array.isArray(payload.skills)) {
      return null;
    }
    var skills = [];
    for (var index = 0; index < payload.skills.length; index += 1) {
      var id = payload.skills[index];
      if (typeof id === 'string' && id.length > 0 && id.length <= 64) {
        skills.push(id);
      }
    }
    return skills;
  }

  // Rewrite a spoken skill name to the exact registered kebab-case ID when it
  // is followed by the standalone word "skill". Only known IDs match, so
  // ordinary prose is left alone; surrounding text and the word "skill" are
  // preserved. The helper is pure, idempotent, and never mutates the catalog.
  function normalizeSkillNames(text, skills) {
    var value = String(text == null ? '' : text);
    if (!value || !Array.isArray(skills)) {
      return value;
    }
    var ids = [];
    for (var skillIndex = 0; skillIndex < skills.length; skillIndex += 1) {
      var candidate = skills[skillIndex];
      if (typeof candidate === 'string' && candidate.length > 0 && candidate.length <= 64) {
        ids.push(candidate);
      }
    }
    // Longest first keeps overlapping IDs deterministic when one spoken form
    // is a sub-phrase of another.
    ids.sort(function (left, right) {
      return right.length - left.length;
    });
    for (var index = 0; index < ids.length; index += 1) {
      var id = ids[index];
      var words = id.split('-');
      var namePattern = '';
      for (var wordIndex = 0; wordIndex < words.length; wordIndex += 1) {
        if (wordIndex > 0) {
          namePattern += '\\s+';
        }
        namePattern += escapeRegExp(words[wordIndex]);
      }
      var matcher = new RegExp(
        "(^|[^\\w-])(" + namePattern + ")(\\s+skill)(?![\\w'-])",
        'gi'
      );
      value = value.replace(matcher, function (_match, lead, _spoken, suffix) {
        return lead + id + suffix;
      });
    }
    return value;
  }

  function promptText(value, max) {
    return logic.truncateCodePoints(logic.sanitizeTranscript(value), max);
  }

  function promptSentence(value, max) {
    var text = promptText(value, max);
    if (!text) {
      return '';
    }
    var last = text.charAt(text.length - 1);
    if (last !== '.' && last !== '!' && last !== '?') {
      text += '.';
    }
    return text;
  }

  function validPromptIdentity(frame) {
    return !!frame && typeof frame === 'object' &&
      (frame.kind === 'form' || frame.kind === 'permission') &&
      typeof frame.id === 'string' && !!frame.id &&
      typeof frame.sessionID === 'string' && !!frame.sessionID;
  }

  // Validate one SSE prompt frame. Optional UI fields are bounded/ignored by
  // the renderer, matching the existing permissive field handling.
  function normalizePromptFrame(frame) {
    if (!validPromptIdentity(frame)) {
      return null;
    }
    if (frame.action !== 'open' && frame.action !== 'closed') {
      return null;
    }
    return frame;
  }

  // Validate one SSE text frame. UUIDs are checked for truthiness to preserve
  // the existing relay boundary; delta text and ordinal types are checked by
  // the caller/renderer.
  function normalizeTextFrame(frame) {
    if (!frame || typeof frame !== 'object') {
      return null;
    }
    if (!frame.sessionID || !frame.messageID) {
      return null;
    }
    return frame;
  }

  function normalizeStatusState(payload) {
    return payload && typeof payload === 'object' && typeof payload.state === 'string'
      ? payload.state
      : '';
  }

  function promptSpeechText(frame) {
    if (!validPromptIdentity(frame) || frame.action !== 'open') {
      return '';
    }
    var parts = [];
    if (frame.kind === 'form') {
      parts.push(promptSentence(frame.title, MAX_PROMPT_FIELD_CHARS) || 'OpenCode question.');
      var fields = Array.isArray(frame.fields) ? frame.fields : [];
      var fieldLimit = Math.min(fields.length, MAX_PROMPT_FIELDS);
      for (var fieldIndex = 0; fieldIndex < fieldLimit; fieldIndex += 1) {
        var field = fields[fieldIndex];
        if (!field || typeof field !== 'object') {
          continue;
        }
        var fieldTitle = promptSentence(field.title, MAX_PROMPT_FIELD_CHARS);
        if (fieldTitle) {
          parts.push(fieldTitle);
        }
        var fieldDescription = promptSentence(field.description, MAX_PROMPT_FIELD_CHARS);
        if (fieldDescription) {
          parts.push(fieldDescription);
        }
        if (field.type === 'multiselect') {
          parts.push('Multiple choices are allowed.');
        }
        var options = Array.isArray(field.options) ? field.options : [];
        var optionLimit = Math.min(options.length, MAX_PROMPT_OPTIONS);
        for (var optionIndex = 0; optionIndex < optionLimit; optionIndex += 1) {
          var option = options[optionIndex];
          if (!option || typeof option !== 'object') {
            continue;
          }
          var label = promptText(option.label, MAX_PROMPT_FIELD_CHARS);
          if (!label) {
            continue;
          }
          var optionText = promptSentence('Option ' + (optionIndex + 1) + ': ' + label, MAX_PROMPT_FIELD_CHARS + 32);
          if (optionText) {
            parts.push(optionText);
          }
          var optionDescription = promptSentence(option.description, MAX_PROMPT_FIELD_CHARS);
          if (optionDescription) {
            parts.push(optionDescription);
          }
        }
        if (field.custom === true) {
          parts.push('You can type your own answer.');
        }
      }
    } else {
      var actionName = promptSentence(frame.actionName, MAX_PROMPT_FIELD_CHARS);
      parts.push(actionName ? 'Permission requested: ' + actionName : 'Permission requested.');
      var resources = Array.isArray(frame.resources) ? frame.resources : [];
      var resourceItems = [];
      var resourceLimit = Math.min(resources.length, 8);
      for (var resourceIndex = 0; resourceIndex < resourceLimit; resourceIndex += 1) {
        var resource = promptText(resources[resourceIndex], MAX_PROMPT_FIELD_CHARS);
        if (resource) {
          resourceItems.push(resource);
        }
      }
      if (resourceItems.length > 0) {
        parts.push('Resource' + (resourceItems.length === 1 ? '' : 's') + ': ' + resourceItems.join(', ') + '.');
      }
      var message = promptSentence(frame.message, MAX_PROMPT_FIELD_CHARS);
      if (message) {
        parts.push(message);
      }
      parts.push(frame.alwaysAllow === true
        ? 'Options: Allow once, Always allow, or Reject.'
        : 'Options: Allow once, or Reject.');
    }
    return logic.truncateCodePoints(parts.join(' '), MAX_PROMPT_SPEECH_CHARS);
  }

  function promptRoute(frame, options) {
    if (!validPromptIdentity(frame) || frame.action !== 'open') {
      return 'pass';
    }
    if (!options || typeof options !== 'object' ||
      options.opencode !== true || options.buffer === true) {
      return 'pass';
    }
    return frame.kind === 'form' ? 'dismiss-form' : 'hold-permission';
  }

  RemoteDev.opencodeVoiceLogic = {
    skillCatalogFromPayload: skillCatalogFromPayload,
    normalizeSkillNames: normalizeSkillNames,
    promptSpeechText: promptSpeechText,
    promptRoute: promptRoute,
    normalizePromptFrame: normalizePromptFrame,
    normalizeTextFrame: normalizeTextFrame,
    normalizeStatusState: normalizeStatusState
  };
})();
