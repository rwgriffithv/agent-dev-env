(function () {
  'use strict';

  var RemoteDev = window.RemoteDev;
  if (!RemoteDev) {
    return;
  }
  var speechClient = window.SpeechClient;
  var voiceText = RemoteDev.voiceText;
  var logic = RemoteDev.logic;
  var voiceCore = RemoteDev.voiceCore;
  var opencodeVoice = RemoteDev.opencodeVoice;
  var opencodeVoiceLogic = RemoteDev.opencodeVoiceLogic;
  var terminal = RemoteDev.terminalEffects;
  if (!speechClient || typeof speechClient.createSpeechController !== 'function' ||
    !voiceText || typeof voiceText.SpeechStream !== 'function' ||
    typeof voiceText.chunkSpeech !== 'function' ||
    !logic || typeof logic.sanitizeTranscript !== 'function' ||
    typeof logic.normalizeTranscriptCase !== 'function' ||
    typeof logic.punctuateTranscript !== 'function' ||
    typeof logic.truncateCodePoints !== 'function' ||
    typeof logic.dictationAction !== 'function' ||
    !voiceCore || typeof voiceCore.create !== 'function' ||
    !opencodeVoice || typeof opencodeVoice.create !== 'function' ||
    !opencodeVoiceLogic ||
    typeof opencodeVoiceLogic.skillCatalogFromPayload !== 'function' ||
    typeof opencodeVoiceLogic.normalizeSkillNames !== 'function' ||
    typeof opencodeVoiceLogic.promptSpeechText !== 'function' ||
    typeof opencodeVoiceLogic.promptRoute !== 'function' ||
    typeof opencodeVoiceLogic.normalizePromptFrame !== 'function' ||
    typeof opencodeVoiceLogic.normalizeTextFrame !== 'function' ||
    typeof opencodeVoiceLogic.normalizeStatusState !== 'function' ||
    !terminal ||
    typeof terminal.executeDictation !== 'function' ||
    typeof terminal.sendEscape !== 'function' ||
    typeof terminal.showStatus !== 'function' ||
    typeof terminal.getInputContext !== 'function' ||
    typeof terminal.onPaneChange !== 'function' ||
    typeof terminal.onPaneReset !== 'function') {
    // A required module failed to load. Leave Voice hidden instead of exposing
    // a half-wired control; the terminal itself remains usable.
    return;
  }

  var adapter = opencodeVoice.create({
    opencodeVoiceLogic: opencodeVoiceLogic,
    voiceText: voiceText,
    terminal: terminal
  });
  if (!adapter) {
    return;
  }
  var core = voiceCore.create({
    speechClient: speechClient,
    voiceText: voiceText,
    source: adapter,
    dictate: adapter.dictate,
    showStatus: terminal.showStatus
  });
  if (!core) {
    return;
  }
  RemoteDev.voiceTakeover = core.takeover;
  RemoteDev.voiceResume = core.resume;
})();
