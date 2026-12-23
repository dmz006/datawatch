const LOAD_FAILURE_PREFIX = 'app did not load:';
const FAILED_STATUS_FROM = 400;
const MAX_SAME_ADDRESS_NAVIGATIONS = 4;

export function attachLoadGuard(page, { base }) {
  let failure = null;
  const navigations = new Map();

  const fail = (message) => {
    if (!failure) failure = message;
  };

  const onResponse = (response) => {
    if (response.request().resourceType() !== 'document') return;
    const status = response.status();
    if (status >= FAILED_STATUS_FROM) {
      fail(`${LOAD_FAILURE_PREFIX} ${response.url()} answered HTTP ${status}`);
    }
  };

  const onRequestFailed = (request) => {
    const type = request.resourceType();
    if (type !== 'document' && type !== 'script') return;
    if (new URL(request.url()).hostname !== new URL(base).hostname) return;
    const errorText = request.failure()?.errorText || 'unknown error';
    fail(`${LOAD_FAILURE_PREFIX} ${request.url()} failed: ${errorText}`);
  };

  const onFrameNavigated = (frame) => {
    if (frame.parentFrame() !== null) return;
    navigations.set(frame.url(), (navigations.get(frame.url()) || 0) + 1);
  };

  page.on('response', onResponse);
  page.on('requestfailed', onRequestFailed);
  page.on('framenavigated', onFrameNavigated);

  return {
    check() {
      if (failure) throw new Error(failure);
      for (const [address, count] of navigations) {
        if (count > MAX_SAME_ADDRESS_NAVIGATIONS) {
          throw new Error(`${LOAD_FAILURE_PREFIX} ${address} was opened ${count} times in one load (limit ${MAX_SAME_ADDRESS_NAVIGATIONS})`);
        }
      }
    },
    detach() {
      page.off('response', onResponse);
      page.off('requestfailed', onRequestFailed);
      page.off('framenavigated', onFrameNavigated);
    },
  };
}
