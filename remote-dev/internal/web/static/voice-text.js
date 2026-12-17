(function () {
  'use strict';

  var RemoteDev = window.RemoteDev;
  if (!RemoteDev) {
    return;
  }

  var MAX_MESSAGE_CHARS = 6000;
  var MAX_UTTERANCE_CHARS = 200;

  // SpeechStream turns one assistant message into speakable sentences. It
  // buffers deltas in arrival order, strips markdown, skips fenced code, and
  // emits prose through onSentence. It is deliberately free of browser state
  // so the Node test can exercise it without a window.
  //
  // The caller may supply an opaque part key (string or finite number) on each
  // delta. Deltas with the same key belong to one part and are appended, never
  // deduplicated. A different valid key flushes the previous part; a missing
  // or invalid key appends to the current part without changing it.
  function SpeechStream(onSentence) {
    this.onSentence = typeof onSentence === 'function' ? onSentence : function () {};
    this.partKey = null;
    this.hasPart = false;
    this.pending = '';
    this.chars = 0;
    this.truncated = false;
    this.inFence = false;
    this.fenceChar = '';
    this.fenceLength = 0;
  }

  function validPartKey(value) {
    return typeof value === 'string' ||
      (typeof value === 'number' && isFinite(value));
  }

  SpeechStream.prototype.delta = function (partKey, text) {
    if (typeof text !== 'string') {
      return;
    }
    if (validPartKey(partKey)) {
      if (this.hasPart && partKey !== this.partKey) {
        // A new part starts, so flush the tail of the previous part instead of
        // splicing two unrelated parts into one sentence.
        this.extract(true);
        // Fence markers belong to one part. A new part must not inherit an
        // unclosed fence from the previous part, or all of its prose is
        // skipped.
        this.resetFence();
      }
      this.partKey = partKey;
      this.hasPart = true;
    }
    this.feed(text);
  };

  SpeechStream.prototype.end = function () {
    this.extract(true);
  };

  SpeechStream.prototype.resetFence = function () {
    this.inFence = false;
    this.fenceChar = '';
    this.fenceLength = 0;
  };

  SpeechStream.prototype.feed = function (chunk) {
    if (!chunk || this.truncated) {
      return;
    }
    var room = MAX_MESSAGE_CHARS - this.chars;
    if (room <= 0) {
      this.truncated = true;
      return;
    }
    if (chunk.length > room) {
      chunk = chunk.slice(0, room);
      this.truncated = true;
    }
    this.chars += chunk.length;
    this.pending += chunk;
    this.extract(false);
  };

  // Commit complete lines and sentences from the pending buffer. Fenced code
  // is skipped line by line; fence state is carried across deltas of one text
  // part and reset when the part changes.
  SpeechStream.prototype.extract = function (final) {
    var buffer = this.pending;
    var consumed = 0;
    var spoken = [];
    var index = 0;
    while (index < buffer.length) {
      var character = buffer.charAt(index);
      if (character === '\n') {
        var line = buffer.slice(consumed, index);
        consumed = index + 1;
        var text = this.processLine(line);
        if (text) {
          spoken.push(text);
        }
        index += 1;
        continue;
      }
      if (!this.inFence && (character === '.' || character === '!' || character === '?')) {
        var nextIndex = index + 1;
        if (nextIndex >= buffer.length) {
          if (!final) {
            break;
          }
          spoken.push(cleanSpeech(buffer.slice(consumed, nextIndex)));
          consumed = nextIndex;
          index = nextIndex;
          continue;
        }
        if (/\s/.test(buffer.charAt(nextIndex))) {
          spoken.push(cleanSpeech(buffer.slice(consumed, nextIndex)));
          consumed = nextIndex;
          index = nextIndex;
          continue;
        }
      }
      index += 1;
    }
    this.pending = buffer.slice(consumed);
    // The message may end without punctuation or a newline. Speak the last
    // fragment on end instead of silently dropping it; an open fence still
    // suppresses it.
    if (final && this.pending) {
      var tail = this.processLine(this.pending);
      this.pending = '';
      if (tail) {
        spoken.push(tail);
      }
    }
    for (var spokenIndex = 0; spokenIndex < spoken.length; spokenIndex += 1) {
      if (spoken[spokenIndex]) {
        this.onSentence(spoken[spokenIndex]);
      }
    }
  };

  SpeechStream.prototype.processLine = function (line) {
    var trimmed = line.trim();
    var match = /^(`{3,}|~{3,})(.*)$/.exec(trimmed);
    if (match) {
      var marker = match[1];
      var character = marker.charAt(0);
      var length = marker.length;
      var remainder = match[2] || '';
      if (!this.inFence) {
        // ```code``` on one line is inline-style code, not an open block.
        if (hasFenceRemainder(remainder, character, length)) {
          return '';
        }
        this.inFence = true;
        this.fenceChar = character;
        this.fenceLength = length;
        return '';
      }
      if (character === this.fenceChar && length >= this.fenceLength) {
        this.inFence = false;
        this.fenceChar = '';
        this.fenceLength = 0;
      }
      return '';
    }
    if (this.inFence) {
      return '';
    }
    return cleanSpeech(trimmed);
  };

  function hasFenceRemainder(text, character, length) {
    var run = 0;
    for (var index = 0; index < text.length; index += 1) {
      if (text.charAt(index) === character) {
        run += 1;
        if (run >= length) {
          return true;
        }
      } else {
        run = 0;
      }
    }
    return false;
  }

  // Speak prose and inline code; drop markdown syntax, turn links into their
  // labels and bare URLs into "link", and leave snake_case identifiers alone.
  function cleanSpeech(text) {
    var value = text;
    value = value.replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1');
    value = value.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1');
    value = value.replace(/`([^`]+)`/g, '$1');
    value = value.replace(/\*\*([^*]+)\*\*/g, '$1');
    value = value.replace(/__([^_]+)__/g, '$1');
    value = value.replace(/\*([^*]+)\*/g, '$1');
    value = value.replace(/(^|[\s([{>])_([^_]+)_(?=$|[\s)\]},.;:!?])/g, '$1$2');
    value = value.replace(/^\s{0,3}#{1,6}\s+/, '');
    value = value.replace(/^\s*>\s?/, '');
    value = value.replace(/^\s*[-*+]\s+/, '');
    value = value.replace(/^\s*\d{1,3}[.)]\s+/, '');
    value = value.replace(/<\/?[A-Za-z][^>]*>/g, '');
    value = value.replace(/https?:\/\/\S+/g, 'link');
    value = value.replace(/\s+/g, ' ').trim();
    if (!value) {
      return '';
    }
    if (/^[-*_=]{3,}$/.test(value)) {
      return '';
    }
    if (value.indexOf('-') !== -1 && /^\|?[\s:|-]+\|?$/.test(value)) {
      return '';
    }
    return value;
  }

  function chunkSpeech(text, maxChars) {
    var limit = typeof maxChars === 'number' && maxChars > 0 ? maxChars : MAX_UTTERANCE_CHARS;
    var cleaned = String(text == null ? '' : text).replace(/\s+/g, ' ').trim();
    var chunks = [];
    while (cleaned.length > limit) {
      var cut = cleaned.lastIndexOf(' ', limit);
      if (cut < 40) {
        cut = limit;
      }
      chunks.push(cleaned.slice(0, cut).trim());
      cleaned = cleaned.slice(cut).trim();
    }
    if (cleaned) {
      chunks.push(cleaned);
    }
    return chunks;
  }

  RemoteDev.voiceText = {
    SpeechStream: SpeechStream,
    cleanSpeech: cleanSpeech,
    chunkSpeech: chunkSpeech
  };
})();
