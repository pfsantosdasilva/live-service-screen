"use strict";

{
  const { byId, request, element, offline } = app;
  const control = byId("control");
  const title = byId("title");
  const notice = byId("notice");
  const blankMark = byId("blank-mark");
  const message = byId("message");
  const previous = byId("previous");
  const blank = byId("blank");
  const next = byId("next");
  const list = byId("order");

  // The order is also read again from time to time: someone may reorder or choose
  // another service, which the stream does not tell.
  const refreshEvery = 15000;

  let state = null; // the newest state heard of
  let order = null;
  let orderJSON = "";
  let busy = false; // one change at a time
  let loading = false;
  let askedFor = ""; // the unknown item the order was last loaded for
  let connected = true;
  let messageTimer = 0;
  let retryTimer = 0;
  let touching = false; // a finger or the mouse is down

  const account = app.start({
    view: control,
    shown() {
      askedFor = "";
      loading = false;
      render();
      loadOrder();
    },
    hidden() {
      clearTimeout(retryTimer);
      say("");
    },
    failed: () => say(offline),
  });

  function say(text) {
    clearTimeout(messageTimer);
    message.textContent = text;
    if (text) messageTimer = setTimeout(() => say(""), 6000);
  }

  function adopt(newer) {
    if (state && newer.version < state.version) return;
    state = newer;
    render();
  }

  // quiet: a refresh nobody asked for, so it says nothing when it fails.
  async function loadOrder(quiet) {
    if (!account.loggedIn() || loading) return;
    loading = true;
    clearTimeout(retryTimer);
    const at = account.turn();
    const { status, data } = await request("GET", "/v1/control");
    if (at !== account.turn()) return;
    loading = false;
    if (status === 401) {
      account.ended();
    } else if (status === 200 && data) {
      const json = JSON.stringify(data.order);
      // The list is built again only if it changed, to keep focus and scroll,
      // and never under a finger: the next refresh will do it.
      if (json !== orderJSON && !(quiet && (touching || busy))) {
        order = data.order;
        orderJSON = json;
        buildList();
      }
      adopt(data.state);
      render();
    } else {
      if (!quiet) say(offline);
      if (!order) retryTimer = setTimeout(loadOrder, 3000);
    }
  }

  async function change(action, body) {
    if (busy || !state) return;
    busy = true;
    say("");
    render();
    const at = account.turn();
    const sent = state.version;
    const { status, data } = await request("POST", "/v1/control/" + action, { ...body, version: sent });
    busy = false;
    if (at === account.turn()) {
      if (status === 401) {
        account.ended();
      } else if (status === 200 && data) {
        adopt(data.state);
      } else if (status === 409 && data) {
        // A restarted server may hold a lower version than this page. Take it
        // unless something newer arrived meanwhile, or every change would fail.
        if (state.version === sent) state = data.state;
        else adopt(data.state);
        say("A tela mudou em outro aparelho. Confira e toque de novo.");
      } else if (status === 422) {
        say("A programação mudou. Confira e toque de novo.");
        loadOrder();
      } else {
        say(offline);
      }
    }
    render();
  }

  next.addEventListener("click", () => change("next"));
  previous.addEventListener("click", () => change("previous"));
  blank.addEventListener("click", () => change("blank", { blank: !state.blank }));

  function buildList() {
    list.replaceChildren();
    for (const item of order.items) {
      list.append(element("h3", item.title));
      item.slides.forEach((slide, index) => {
        const button = element("button", slide.label ? `${slide.label}\n${slide.text}` : slide.text);
        button.type = "button";
        button.dataset.item = item.id;
        button.dataset.slide = index;
        button.addEventListener("click", () => change("goto", { item: item.id, slide: index }));
        list.append(button);
      });
    }
  }

  // The same rule as the server's: an item and slide count only within the same
  // service; from anywhere else, forward enters at the start and back at the end.
  function neighbours(all) {
    let first = 0;
    let count = 0;
    all.forEach((s, i) => {
      if (s.service === state.service && s.item === state.item) {
        if (count === 0) first = i;
        count++;
      }
    });
    return {
      at: count && state.slide < count ? first + state.slide : -1,
      forward: count ? first + Math.min(state.slide, count - 1) + 1 : 0,
      back: count ? first + Math.min(state.slide, count) - 1 : all.length - 1,
      known: count > 0,
    };
  }

  function render() {
    if (!state) return;
    const all = order
      ? order.items.flatMap((item) =>
          item.slides.map((slide, index) => ({ ...slide, service: order.service, item: item.id, slide: index, title: item.title })),
        )
      : [];
    const { at, forward, back, known } = neighbours(all);
    const chosen = Boolean(state.item || state.text || state.label);

    title.textContent =
      at >= 0 ? `${all[at].title} · ${at + 1} de ${all.length}` : chosen ? "Fora da programação" : "Controle do telão";
    blankMark.hidden = !(chosen && state.blank);
    byId("current-text").textContent = chosen ? state.text : "Nada na tela ainda";
    byId("current-label").textContent = chosen ? state.label : "";
    const following = all[forward];
    const nothing = order && !all.length;
    byId("empty").hidden = !nothing;
    byId("empty-text").textContent = !nothing ? "" : order.service ? "Este culto não tem músicas." : "Nenhum culto escolhido.";
    byId("next-text").textContent = following ? following.text : !order ? "Carregando…" : nothing ? "—" : "Fim da programação";
    byId("next-label").textContent = following ? following.label : "";

    next.disabled = busy || !following;
    previous.disabled = busy || !all[back];
    blank.disabled = busy || !chosen;
    blank.textContent = chosen && state.blank ? "Mostrar tela" : "Apagar tela";
    for (const button of list.querySelectorAll("button")) {
      button.disabled = busy;
      const current = at >= 0 && button.dataset.item === state.item && Number(button.dataset.slide) === state.slide;
      if (current) button.setAttribute("aria-current", "true");
      else button.removeAttribute("aria-current");
    }

    // Once for each unknown item, so that one that stays unknown does not loop.
    const key = `${state.service}/${state.item}`;
    if (order && state.item && !known && askedFor !== key && account.loggedIn() && !loading) {
      askedFor = key;
      loadOrder();
    }
  }

  function retry() {
    if (!account.retry()) loadOrder();
  }

  followStream(adopt, (now) => {
    notice.hidden = now;
    const back = now && !connected;
    connected = now;
    if (back) retry();
  });

  // The browser drops the lock when the page is hidden. A refusal is not an
  // error worth showing: the screen may just sleep.
  function stayAwake() {
    if (navigator.wakeLock && document.visibilityState === "visible") {
      navigator.wakeLock.request("screen").catch(() => {});
    }
  }
  document.addEventListener("visibilitychange", () => {
    stayAwake();
    if (document.visibilityState === "visible") retry();
  });
  document.addEventListener("pointerdown", () => (touching = true));
  for (const end of ["pointerup", "pointercancel"]) document.addEventListener(end, () => (touching = false));
  setInterval(() => {
    if (document.visibilityState === "visible") loadOrder(true);
  }, refreshEvery);
  stayAwake();
}
