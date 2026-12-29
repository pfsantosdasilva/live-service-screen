"use strict";

{
  const byId = (id) => document.getElementById(id);
  const login = byId("login");
  const form = byId("login-form");
  const password = byId("password");
  const reveal = byId("reveal");
  const loginButton = byId("login-button");
  const loginMessage = byId("login-message");
  const control = byId("control");
  const logout = byId("logout");
  const title = byId("title");
  const notice = byId("notice");
  const blankMark = byId("blank-mark");
  const message = byId("message");
  const previous = byId("previous");
  const blank = byId("blank");
  const next = byId("next");
  const list = byId("order");

  const timeout = 8000;
  const offline = "Sem conexão com o servidor. Tente de novo.";

  let state = null; // the newest state heard of
  let order = null;
  let orderJSON = "";
  let session = 0; // grows at each login and logout, to drop late answers
  let loggedIn = false;
  let unchecked = false; // the first look for a session got no answer
  let busy = false; // one change at a time
  let loading = false;
  let askedFor = ""; // the unknown item the order was last loaded for
  let connected = true;
  let messageTimer = 0;
  let retryTimer = 0;

  // request never throws: status 0 means that no answer came.
  async function request(method, url, body) {
    const abort = new AbortController();
    const timer = setTimeout(() => abort.abort(), timeout);
    try {
      const options = { method, signal: abort.signal };
      if (body) {
        options.headers = { "Content-Type": "application/json" };
        options.body = JSON.stringify(body);
      }
      const response = await fetch(url, options);
      const text = await response.text();
      let data = null;
      try {
        data = JSON.parse(text);
      } catch {
        // No body, or one from something in between.
      }
      return { status: response.status, data, retryAfter: Number(response.headers.get("Retry-After")) };
    } catch {
      return { status: 0 };
    } finally {
      clearTimeout(timer);
    }
  }

  function showLogin(text) {
    session++;
    loggedIn = false;
    clearTimeout(retryTimer);
    say("");
    loginMessage.textContent = text;
    control.hidden = true;
    login.hidden = false;
  }

  function showControl() {
    session++;
    loggedIn = true;
    askedFor = "";
    loading = false;
    password.value = "";
    showPassword(false);
    loginMessage.textContent = "";
    login.hidden = true;
    control.hidden = false;
    render();
    loadOrder();
  }

  const ended = () => showLogin("Sua sessão terminou. Entre de novo.");

  async function checkSession() {
    const at = session;
    const { status } = await request("GET", "/v1/session");
    if (at !== session) return;
    unchecked = status !== 200 && status !== 401;
    if (status === 200) showControl();
    else showLogin(unchecked ? offline : "");
  }

  function showPassword(visible) {
    password.type = visible ? "text" : "password";
    reveal.textContent = visible ? "Ocultar senha" : "Mostrar senha";
    reveal.setAttribute("aria-pressed", String(visible));
  }

  // Hidden: it tells the phone's password manager which account this is.
  form.addEventListener("change", () => {
    byId("username").value = form.elements.namedItem("name").value;
  });

  reveal.addEventListener("click", () => showPassword(password.type === "password"));

  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (loginButton.disabled) return;
    loginButton.disabled = reveal.disabled = true;
    loginMessage.textContent = "Entrando…";
    const at = ++session;
    const answer = await request("POST", "/v1/session", {
      name: form.elements.namedItem("name").value,
      password: password.value,
    });
    loginButton.disabled = reveal.disabled = false;
    if (at !== session) return;
    unchecked = false;
    if (answer.status === 200) {
      showControl();
    } else if (answer.status === 401) {
      loginMessage.textContent = "Senha incorreta.";
    } else if (answer.status === 429) {
      const minutes = Math.max(1, Math.ceil(answer.retryAfter / 60) || 1);
      const unit = minutes === 1 ? "minuto" : "minutos";
      loginMessage.textContent = `Muitas tentativas. Aguarde ${minutes} ${unit} e tente de novo.`;
    } else if (answer.status === 503) {
      loginMessage.textContent = "O servidor está ocupado. Tente de novo.";
    } else if (answer.status === 0) {
      loginMessage.textContent = offline;
    } else {
      loginMessage.textContent = "Não foi possível entrar. Tente de novo.";
    }
  });

  logout.addEventListener("click", async () => {
    logout.disabled = true;
    const at = session;
    const { status } = await request("DELETE", "/v1/session");
    logout.disabled = false;
    if (at !== session) return;
    if (status === 204 || status === 401) showLogin("");
    else say(offline);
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

  async function loadOrder() {
    if (!loggedIn || loading) return;
    loading = true;
    clearTimeout(retryTimer);
    const at = session;
    const { status, data } = await request("GET", "/v1/control");
    if (at !== session) return;
    loading = false;
    if (status === 401) {
      ended();
    } else if (status === 200 && data) {
      const json = JSON.stringify(data.order);
      // The list is built again only if it changed, to keep focus and scroll.
      if (json !== orderJSON) {
        order = data.order;
        orderJSON = json;
        buildList();
      }
      adopt(data.state);
      render();
    } else {
      say(offline);
      if (!order) retryTimer = setTimeout(loadOrder, 3000);
    }
  }

  async function change(action, body) {
    if (busy || !state) return;
    busy = true;
    say("");
    render();
    const at = session;
    const sent = state.version;
    const { status, data } = await request("POST", "/v1/control/" + action, { ...body, version: sent });
    busy = false;
    if (at === session) {
      if (status === 401) {
        ended();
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

  function element(tag, text) {
    const made = document.createElement(tag);
    made.textContent = text;
    return made;
  }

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
    byId("next-text").textContent = following ? following.text : order ? "Fim da programação" : "Carregando…";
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
    if (order && state.item && !known && askedFor !== key && loggedIn && !loading) {
      askedFor = key;
      loadOrder();
    }
  }

  function retry() {
    // Not during a login: its answer would be dropped as late.
    if (unchecked && !loginButton.disabled) checkSession();
    else loadOrder();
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
  stayAwake();
  checkSession();
}
