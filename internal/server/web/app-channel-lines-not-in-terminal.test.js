// A session with no Channel tab must not get channel lines drawn over its terminal.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'app.js'), 'utf8');
const start = src.indexOf('function handleChannelReply(');
const body = src.slice(start, src.indexOf('\n}\n', start) + 3);

function deliver(ids) {
  const areas = Object.fromEntries(ids.map((id) => [id, { added: [], appendChild(d) { this.added.push(d); } }]));
  const document = {
    getElementById: (id) => areas[id] || null,
    querySelector: () => areas[ids[0]] || null,
    createElement: () => ({}),
  };
  const state = { channelReplies: {}, activeView: 'session-detail', activeSession: 's1' };
  new Function('state', 'document', `${body}; return handleChannelReply;`)(state, document)(
    { text: 'Working', session_id: 's1', direction: 'incoming' });
  return { areas, state };
}

test('a terminal-only session keeps its terminal clean', () => {
  const { areas, state } = deliver(['outputAreaTmux', 'outputAreaStatus']);
  assert.equal(areas.outputAreaTmux.added.length, 0);
  assert.equal(areas.outputAreaStatus.added.length, 0);
  assert.equal(state.channelReplies.s1.length, 1);
});

test('a session with a Channel tab still shows the line there', () => {
  const { areas } = deliver(['outputAreaTmux', 'outputAreaChannel']);
  assert.equal(areas.outputAreaChannel.added.length, 1);
  assert.equal(areas.outputAreaTmux.added.length, 0);
});

test('a chat session still shows the line in the chat', () => {
  const { areas } = deliver(['chatArea']);
  assert.equal(areas.chatArea.added.length, 1);
});
