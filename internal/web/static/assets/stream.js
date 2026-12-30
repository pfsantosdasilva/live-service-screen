"use strict";

// followStream calls onState with each newer slide state and onConnection when
// the stream is lost or back. It reconnects for as long as the page is open.
function followStream(onState, onConnection) {
  const silenceLimit = 40000; // the server pings every 15 s
  const wakeLimit = 17000; // a page just shown again expects the next ping on time
  const firstDelay = 1000;
  const maxDelay = 10000;
  let source = null;
  let delay = firstDelay;
  let retryTimer = 0;
  let watchdog = 0;
  let lastHeard = 0;
  let version = -1;

  function heard() {
    lastHeard = Date.now();
    onConnection(true);
    arm(silenceLimit);
  }

  function arm(limit) {
    clearTimeout(watchdog);
    watchdog = setTimeout(lost, limit);
  }

  function close() {
    clearTimeout(retryTimer);
    clearTimeout(watchdog);
    if (source) source.close();
    source = null;
  }

  // EventSource gives up for good after some errors, so it is always replaced.
  function lost() {
    close();
    onConnection(false);
    retryTimer = setTimeout(connect, Math.min(maxDelay, delay * (1 + Math.random() / 2)));
    delay = Math.min(maxDelay, delay * 2);
  }

  function connect() {
    close();
    source = new EventSource("/v1/live/stream");
    source.addEventListener("open", heard);
    source.addEventListener("ping", () => {
      // Only a stream that lasted resets the delay: one that opens and drops
      // at once must not be retried at full speed for ever.
      delay = firstDelay;
      heard();
    });
    source.addEventListener("error", lost);
    source.addEventListener("state", (event) => {
      heard();
      let state;
      try {
        state = JSON.parse(event.data);
      } catch {
        return;
      }
      if (state.version < version) return;
      version = state.version;
      onState(state);
    });
    arm(silenceLimit);
  }

  // A stream heard from recently is kept: switching pages must not drop it.
  // After a longer sleep it may be dead without an error, so it is replaced.
  function wake() {
    const left = wakeLimit - (Date.now() - lastHeard);
    if (source && left > 0 && left <= wakeLimit) arm(left);
    else connect();
  }

  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") wake();
  });
  window.addEventListener("online", connect);
  connect();
}
