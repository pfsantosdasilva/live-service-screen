"use strict";

{
  const stage = document.getElementById("stage");
  const slide = document.getElementById("slide");
  const label = document.getElementById("label");
  const dot = document.getElementById("dot");
  // Below this part of the screen height, long lines are wrapped instead.
  const smallestUnwrapped = 0.06;

  // largestFit returns the largest font size in pixels at which the slide fits.
  function largestFit() {
    let low = 1;
    let high = stage.clientHeight;
    while (low < high) {
      const size = Math.ceil((low + high) / 2);
      slide.style.fontSize = size + "px";
      if (slide.offsetHeight <= stage.clientHeight && slide.scrollWidth <= slide.clientWidth) {
        low = size;
      } else {
        high = size - 1;
      }
    }
    slide.style.fontSize = low + "px";
    return low;
  }

  // The author's lines are kept whole unless that makes the letters too small.
  function fit() {
    slide.style.whiteSpace = "pre";
    if (largestFit() >= window.innerHeight * smallestUnwrapped) return;
    slide.style.whiteSpace = "pre-wrap";
    largestFit();
  }

  followStream(
    (state) => {
      slide.textContent = state.blank ? "" : state.text;
      label.textContent = state.blank ? "" : state.label;
      fit();
    },
    (connected) => {
      dot.hidden = connected;
    },
  );

  window.addEventListener("resize", fit);
  document.fonts.ready.then(fit);

  let idle = 0;
  function rest() {
    clearTimeout(idle);
    document.body.classList.remove("idle");
    idle = setTimeout(() => document.body.classList.add("idle"), 3000);
  }
  window.addEventListener("mousemove", rest);
  rest();

  // The browser drops the lock when the page is hidden. A refusal is not an
  // error worth showing: the screen may just sleep.
  function stayAwake() {
    if (navigator.wakeLock && document.visibilityState === "visible") {
      navigator.wakeLock.request("screen").catch(() => {});
    }
  }
  document.addEventListener("visibilitychange", stayAwake);
  stayAwake();
}
