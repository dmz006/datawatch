import { test } from 'node:test';
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';

import { attachLoadGuard } from './load-guard.mjs';

const BASE = 'http://127.0.0.1:18080/';

function fakePage() {
  return new EventEmitter();
}

function documentResponse(url, status) {
  return {
    url: () => url,
    status: () => status,
    request: () => ({ resourceType: () => 'document', url: () => url }),
  };
}

function failedRequest(url, resourceType, errorText) {
  return {
    url: () => url,
    resourceType: () => resourceType,
    failure: () => ({ errorText }),
  };
}

function mainFrameAt(url) {
  return { url: () => url, parentFrame: () => null };
}

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('a 500 on the main document makes check() throw with the address and the status', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  page.emit('response', documentResponse(BASE, 500));
  assert.throws(() => guard.check(), (err) => {
    assert.ok(err.message.startsWith('app did not load:'), err.message);
    assert.ok(err.message.includes(BASE), err.message);
    assert.ok(err.message.includes('500'), err.message);
    return true;
  });
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('a failed main-document request names the address and the failure text', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  page.emit('requestfailed', failedRequest(BASE, 'document', 'net::ERR_CONNECTION_REFUSED'));
  assert.throws(() => guard.check(), (err) => {
    assert.ok(err.message.startsWith('app did not load:'), err.message);
    assert.ok(err.message.includes(BASE), err.message);
    assert.ok(err.message.includes('net::ERR_CONNECTION_REFUSED'), err.message);
    return true;
  });
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('five main-frame navigations to one address inside one load make check() throw and name the count', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  for (let i = 0; i < 5; i++) page.emit('framenavigated', mainFrameAt(BASE));
  assert.throws(() => guard.check(), (err) => {
    assert.ok(err.message.startsWith('app did not load:'), err.message);
    assert.ok(err.message.includes(BASE), err.message);
    assert.ok(err.message.includes('5'), err.message);
    return true;
  });
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('a goto and a reload with only 200 responses leave check() silent', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  page.emit('response', documentResponse(BASE, 200));
  page.emit('framenavigated', mainFrameAt(BASE));
  page.emit('response', documentResponse(BASE, 200));
  page.emit('framenavigated', mainFrameAt(BASE));
  assert.doesNotThrow(() => guard.check());
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('after detach() a later failing response changes nothing', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  guard.detach();
  page.emit('response', documentResponse(BASE, 500));
  page.emit('requestfailed', failedRequest(BASE, 'document', 'net::ERR_FAILED'));
  assert.doesNotThrow(() => guard.check());
});

function resourceResponse(url, status, resourceType) {
  return {
    url: () => url,
    status: () => status,
    request: () => ({ resourceType: () => resourceType, url: () => url }),
  };
}

function subframeAt(url) {
  return { url: () => url, parentFrame: () => mainFrameAt(BASE) };
}

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('a failed script from the app host makes check() throw', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  page.emit('requestfailed', failedRequest(`${BASE}app.js`, 'script', 'net::ERR_FAILED'));
  assert.throws(() => guard.check(), /app did not load: .*app\.js failed: net::ERR_FAILED/);
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('a failed script from another host does not stop the story', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  page.emit('requestfailed', failedRequest('https://cdnjs.example.invalid/qrcode.min.js', 'script', 'net::ERR_FAILED'));
  assert.doesNotThrow(() => guard.check());
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('a main document answering 404 makes check() throw', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  page.emit('response', documentResponse(BASE, 404));
  assert.throws(() => guard.check(), /HTTP 404/);
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('four main-frame navigations to one address do not throw', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  for (let i = 0; i < 4; i++) page.emit('framenavigated', mainFrameAt(BASE));
  assert.doesNotThrow(() => guard.check());
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('a failing script response is not a document failure', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  page.emit('response', resourceResponse(`${BASE}app.js`, 500, 'script'));
  assert.doesNotThrow(() => guard.check());
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('five subframe navigations do not count toward the limit', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  for (let i = 0; i < 5; i++) page.emit('framenavigated', subframeAt(`${BASE}frame`));
  assert.doesNotThrow(() => guard.check());
  guard.detach();
});

// Source: docs/test-coverage.md, "PWA Playwright Suite": a story that cannot load the app stops with `app did not load:` and the failing address instead of waiting for the splash screen.
test('five main-frame navigations to an address other than base throw', () => {
  const page = fakePage();
  const guard = attachLoadGuard(page, { base: BASE });
  const other = 'https://127.0.0.1:18443/';
  for (let i = 0; i < 5; i++) page.emit('framenavigated', mainFrameAt(other));
  assert.throws(() => guard.check(), (err) => {
    assert.ok(err.message.includes(other), err.message);
    assert.ok(err.message.includes('5'), err.message);
    return true;
  });
  guard.detach();
});
