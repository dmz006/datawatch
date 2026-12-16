const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('path');
const { vm, buildSandbox, loadScript } = require('./testutil_browser_stub');

function load() {
  const sandbox = buildSandbox();
  sandbox.WebSocket.OPEN = 1;
  sandbox.setTimeout = () => 1;
  sandbox.clearTimeout = () => {};
  vm.createContext(sandbox);
  loadScript(path.join(__dirname, 'app.js'), sandbox);
  vm.runInContext(`
    __sent = [];
    state.activeView = 'session-detail';
    state.activeSession = 's1';
    state.ws = { readyState: WebSocket.OPEN, send(m) { __sent.push(JSON.parse(m)); } };
  `, sandbox);
  return sandbox;
}
const run = (sb, code) => vm.runInContext(code, sb);
const commands = (sb) => run(sb, `__sent.filter(m => m.type === 'command').map(m => m.data.text)`);

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
test('leaving tmux scroll mode sends the scroll-exit command and never Escape', () => {
  const sb = load();
  run(sb, `state._scrollMode = true; state._scrollUseClientHistory = false; exitScrollMode();`);
  const sent = commands(sb);
  assert.deepEqual(Array.from(sent), ['tmux-scroll-exit s1']);
  assert.ok(!sent.some((t) => t.includes('Escape')));
  assert.equal(run(sb, 'state._scrollMode'), false);
});

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
test('leaving client-history scroll mode (opencode) sends no command', () => {
  const sb = load();
  run(sb, `state._scrollMode = true; state._scrollUseClientHistory = true; exitScrollMode();`);
  assert.deepEqual(Array.from(commands(sb)), []);
});

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
test('entering scroll mode and paging up still send the tmux commands', () => {
  const sb = load();
  run(sb, `toggleScrollMode(); scrollPage('up');`);
  assert.deepEqual(Array.from(commands(sb)), ['tmux-copy-mode s1', 'tmux-page-up s1']);
});
