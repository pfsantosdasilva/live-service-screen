"use strict";

// followStream calls onState with each newer slide state and onConnection when
// the stream is lost or back. It reconnects for as long as the page is open.
function followStream(onState, onConnection) {
  const silenceLimit = 40000; // the server pings every 15 s
  const firstDelay = 1000;
  const maxDelay = 10000;
  let source = null;
  let delay = firstDelay;
  let retryTimer = 0;
  let watchdog = 0;
  let version = -1;

  function heard() {
    delay = firstDelay;
    onConnection(true);
    arm();
  }

  function arm() {
    clearTimeout(watchdog);
    watchdog = setTimeout(lost, silenceLimit);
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
    source.addEventListener("ping", heard);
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
    arm();
  }

  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") connect();
  });
  window.addEventListener("online", connect);
  connect();
}
