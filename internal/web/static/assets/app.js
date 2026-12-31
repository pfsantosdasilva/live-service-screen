"use strict";

// What the pages with a login share: requests, the login form and small helpers.
const app = {
  offline: "Sem conexão com o servidor. Tente de novo.",
  byId: (id) => document.getElementById(id),

  element(tag, text = "", className = "") {
    const made = document.createElement(tag);
    made.textContent = text;
    if (className) made.className = className;
    if (tag === "button") made.type = "button";
    return made;
  },

  // request never throws: status 0 means that no answer came.
  async request(method, url, body) {
    const abort = new AbortController();
    const timer = setTimeout(() => abort.abort(), 8000);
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
  },

  // problem says in plain words why a request was refused.
  problem({ status, data }) {
    if (status === 0) return app.offline;
    const known = {
      song_in_use: "Um culto usa esta música. Tire-a do culto antes de excluir.",
      library_full: "A biblioteca está cheia. Exclua uma música antes.",
      services_full: "Há cultos demais guardados. Exclua um antes.",
      lyrics_too_large: "A letra é grande demais (o limite é 20 KB).",
      invalid_title: "Confira o título: ele é obrigatório, em uma só linha e não muito longo.",
      invalid_author: "Confira o autor: uma só linha, não muito longa. Para confirmar o domínio público, ele é obrigatório.",
      invalid_translator: "Confira o tradutor: uma só linha, não muito longa.",
      invalid_source:
        "Confira onde foi verificado: uma só linha, não muito longa. Para confirmar o domínio público, é obrigatório.",
      song_not_public_domain: "Só entra no culto música confirmada como domínio público. Confira em Músicas.",
      invalid_lyrics: "Confira a letra: há algo nela que não pode ser usado.",
      invalid_date: "Confira a data.",
      invalid_items: "Confira os itens do culto (o limite é 50). Uma das músicas pode ter sido apagada.",
      invalid_reference: "Confira os versículos do culto.",
      invalid_announcement: "Confira os avisos do culto: título e texto são obrigatórios e não muito longos.",
      body_too_large: "É texto demais para salvar de uma vez. Encurte os avisos.",
      invalid_query: "A busca é longa demais.",
      local_read_only: "Sem alterações neste computador: edite músicas e cultos no site, pela internet.",
      not_found: "Não encontrado: talvez tenha sido apagado em outro aparelho.",
      unauthorized: "Sua sessão terminou. Entre de novo.",
    };
    return known[data?.error?.code] || "Não foi possível concluir. Tente de novo.";
  },

  // start runs the login of a page. view is shown only to a logged-in account.
  // canLogOut may refuse, and left runs after a logout that was asked for.
  start({ view, shown, hidden, failed, canLogOut, left }) {
    const { byId, request, offline } = app;
    const login = byId("login");
    const form = byId("login-form");
    const password = byId("password");
    const reveal = byId("reveal");
    const loginButton = byId("login-button");
    const loginMessage = byId("login-message");
    const logout = byId("logout");

    let turn = 0; // grows at each login and logout, to drop late answers
    let loggedIn = false;
    let unchecked = false; // the first look for a session got no answer

    function showLogin(text) {
      turn++;
      loggedIn = false;
      hidden?.();
      loginMessage.textContent = text;
      view.hidden = true;
      login.hidden = false;
    }

    function showView() {
      turn++;
      loggedIn = true;
      password.value = "";
      showPassword(false);
      loginMessage.textContent = "";
      login.hidden = true;
      view.hidden = false;
      shown();
    }

    async function check() {
      const at = turn;
      const { status } = await request("GET", "/v1/session");
      if (at !== turn) return;
      unchecked = status !== 200 && status !== 401;
      if (status === 200) showView();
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
      const at = ++turn;
      const answer = await request("POST", "/v1/session", {
        name: form.elements.namedItem("name").value,
        password: password.value,
      });
      loginButton.disabled = reveal.disabled = false;
      if (at !== turn) return;
      unchecked = false;
      if (answer.status === 200) {
        showView();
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
      if (canLogOut && !canLogOut()) return;
      logout.disabled = true;
      const at = turn;
      const { status } = await request("DELETE", "/v1/session");
      logout.disabled = false;
      if (at !== turn) return;
      if (status === 204 || status === 401) {
        left?.();
        showLogin("");
      } else failed?.();
    });

    // Once the script that called this has run to its end.
    queueMicrotask(check);

    return {
      turn: () => turn,
      loggedIn: () => loggedIn,
      ended: () => showLogin("Sua sessão terminou. Entre de novo."),
      // Looks again for a session if the first look got no answer. Not during a
      // login: its answer would be dropped as late.
      retry() {
        if (!unchecked || loginButton.disabled) return false;
        check();
        return true;
      },
    };
  },

  // later runs run once the calls stop for a moment.
  later(run, wait = 300) {
    let timer = 0;
    return () => {
      clearTimeout(timer);
      timer = setTimeout(run, wait);
    };
  },

  // pager fills list with what url finds, one page at a time. An answer to an
  // older search than the last one is dropped.
  pager({ url, key, list, more, status, row, empty, account }) {
    let asked = 0;
    let count = 0;
    async function load(again) {
      const mine = ++asked;
      const at = account().turn();
      const offset = again ? 0 : count;
      more.disabled = true;
      const answer = await app.request("GET", url(offset));
      if (mine !== asked || at !== account().turn()) return;
      more.disabled = false;
      if (answer.status === 401) return account().ended();
      if (answer.status !== 200 || !answer.data) {
        status.textContent = app.problem(answer);
        return;
      }
      if (again) {
        list.replaceChildren();
        count = 0;
      }
      for (const found of answer.data[key]) list.append(row(found));
      count += answer.data[key].length;
      more.hidden = !answer.data.more;
      status.textContent = count ? "" : empty;
    }
    more.addEventListener("click", () => load(false));
    return () => load(true);
  },
};
