"use strict";

{
  const waiting = document.getElementById("waiting");
  const label = document.getElementById("label");
  const slide = document.getElementById("slide");
  const notice = document.getElementById("notice");

  followStream(
    (state) => {
      const shown = !state.blank && Boolean(state.text || state.label);
      // Unchanged text is left alone, so that it is not read aloud again.
      const text = shown ? state.text : "";
      const caption = shown ? state.label : "";
      if (slide.textContent !== text) slide.textContent = text;
      if (label.textContent !== caption) label.textContent = caption;
      slide.hidden = !text;
      label.hidden = !caption;
      // A screen blanked during the service stays empty; version 0 is one never used.
      waiting.hidden = state.version > 0;
    },
    (connected) => {
      notice.hidden = connected;
    },
  );
}
