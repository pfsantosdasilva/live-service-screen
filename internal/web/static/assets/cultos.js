"use strict";

{
  const { byId, request, element, problem } = app;
  const browse = byId("browse");
  const edit = byId("edit");
  const fields = byId("fields");
  const title = byId("title");
  const date = byId("date");
  const items = byId("items");
  const search = byId("search");
  const message = byId("message");
  const conflict = byId("conflict");
  const newTitle = byId("new-title");
  const newDate = byId("new-date");
  const maxItems = 50;

  let service = null; // the one in the editor: {id, version, items, saved, theirs}

  const values = () => ({
    title: title.value,
    date: date.value,
    items: service.items.map((item) => ({ id: item.id, song_id: item.song_id })),
  });
  const dirty = () => service !== null && JSON.stringify(values()) !== service.saved;
  const discard = () => !dirty() || confirm("Há alterações não salvas. Descartar?");

  const brazilian = (day) => day.split("-").reverse().join("/");

  // The coming Sunday, today if it is one, by the clock of this device.
  function nextSunday() {
    const day = new Date();
    day.setDate(day.getDate() + ((7 - day.getDay()) % 7));
    const two = (n) => String(n).padStart(2, "0");
    return `${day.getFullYear()}-${two(day.getMonth() + 1)}-${two(day.getDate())}`;
  }

  const reload = app.pager({
    url: (offset) => `/v1/services?limit=50&offset=${offset}`,
    key: "services",
    list: byId("list"),
    more: byId("more"),
    status: byId("list-message"),
    empty: "Nenhum culto ainda.",
    account: () => account,
    row(found) {
      const li = element("li");
      const button = element("button", found.title, "row");
      button.append(element("small", brazilian(found.date) + (found.current ? " · Em uso" : "")));
      button.addEventListener("click", () => open(found.id));
      li.append(button);
      return li;
    },
  });

  const findSongs = app.pager({
    url: (offset) => `/v1/songs?limit=10&offset=${offset}&q=${encodeURIComponent(search.value.trim())}`,
    key: "songs",
    list: byId("songs"),
    more: byId("more-songs"),
    status: byId("songs-message"),
    empty: "Nenhuma música encontrada.",
    account: () => account,
    row(found) {
      const li = element("li");
      const button = element("button", "+ " + found.title, "row");
      if (found.author) button.append(element("small", found.author));
      button.addEventListener("click", () => {
        if (service.items.length >= maxItems) {
          message.textContent = `Um culto tem no máximo ${maxItems} músicas.`;
          return;
        }
        service.items.push({ id: "", song_id: found.id, title: found.title });
        showItems();
        message.textContent = `“${found.title}” adicionada na posição ${service.items.length}.`;
      });
      li.append(button);
      return li;
    },
  });

  const account = app.start({
    view: byId("view"),
    shown() {
      newTitle.value ||= "Culto de domingo";
      newDate.value ||= nextSunday();
      reload();
      if (service) findSongs();
    },
    failed: () => (message.textContent = byId("list-message").textContent = app.offline),
    canLogOut: discard,
    left: close,
  });

  function showItems() {
    items.replaceChildren(
      ...service.items.map((item, index) => {
        const li = element("li", "", "item");
        const count = item.slides === undefined ? "" : ` · ${item.slides} slides`;
        li.append(element("p", `${index + 1}. ${item.title}${count}`));
        const actions = element("div", "", "actions");
        const button = (text, label, run, disabled) => {
          const made = element("button", text);
          made.setAttribute("aria-label", `${label}: ${item.title}`);
          made.disabled = disabled;
          made.addEventListener("click", run);
          actions.append(made);
          return made;
        };
        const move = (to, which) => () => {
          service.items.splice(index, 1);
          service.items.splice(to, 0, item);
          showItems();
          // Keep the focus on the item that moved.
          const moved = items.children[to].querySelectorAll("button");
          (moved[which].disabled ? moved[1 - which] : moved[which]).focus();
        };
        button("↑ Subir", "Subir", move(index - 1, 0), index === 0);
        button("↓ Descer", "Descer", move(index + 1, 1), index === service.items.length - 1);
        button("Remover", "Remover", () => {
          service.items.splice(index, 1);
          showItems();
        });
        li.append(actions);
        return li;
      }),
    );
    if (!service.items.length) items.append(element("li", "Nenhuma música ainda.", "hint"));
  }

  // show puts a saved service into the editor.
  function show(saved) {
    service = { id: saved.id, version: saved.version, items: saved.items.map((item) => ({ ...item })) };
    title.value = saved.title;
    date.value = saved.date;
    service.saved = JSON.stringify(values());
    byId("current").hidden = !saved.current;
    conflict.hidden = true;
    message.textContent = "";
    showItems();
    browse.hidden = true;
    edit.hidden = false;
  }

  function close() {
    service = null;
    edit.hidden = true;
    browse.hidden = false;
  }

  function enter(saved) {
    search.value = "";
    show(saved);
    findSongs();
    window.scrollTo(0, 0);
  }

  async function open(id) {
    const at = account.turn();
    byId("list-message").textContent = "Abrindo…";
    const answer = await request("GET", "/v1/services/" + encodeURIComponent(id));
    if (at !== account.turn()) return;
    if (answer.status === 401) return account.ended();
    byId("list-message").textContent = answer.status === 200 ? "" : problem(answer);
    if (answer.status === 200 && discard()) enter(answer.data);
  }

  byId("create").addEventListener("submit", async (event) => {
    event.preventDefault();
    const button = byId("create-button");
    if (button.disabled) return;
    button.disabled = true;
    const at = account.turn();
    const answer = await request("POST", "/v1/services", { title: newTitle.value, date: newDate.value });
    button.disabled = false;
    if (at !== account.turn()) return;
    if (answer.status === 401) return account.ended();
    if (answer.status !== 201) {
      byId("list-message").textContent = problem(answer);
      return;
    }
    byId("list-message").textContent = "";
    reload();
    enter(answer.data);
  });

  // send does one change with the form locked, so that nothing is typed or
  // tapped while it is on its way. It returns null if the answer is not wanted.
  async function send(method, url, body) {
    const at = account.turn();
    const target = service;
    fields.disabled = true;
    message.textContent = "Enviando…";
    const answer = await request(method, url, body);
    fields.disabled = false;
    message.textContent = "";
    if (at !== account.turn() || target !== service) return null;
    if (answer.status === 401) {
      account.ended();
      return null;
    }
    return answer;
  }

  // save returns whether the service is now as the editor has it.
  async function save() {
    conflict.hidden = true;
    const answer = await send("PUT", "/v1/services/" + service.id, { version: service.version, ...values() });
    if (!answer) return false;
    if (answer.status === 200) {
      show(answer.data);
      message.textContent = "Salvo.";
      reload();
      return true;
    }
    if (answer.data?.error?.code === "stale_version") {
      service.theirs = answer.data.service;
      conflict.hidden = false;
    } else {
      message.textContent = problem(answer);
    }
    return false;
  }

  byId("save").addEventListener("click", save);
  byId("theirs").addEventListener("click", () => show(service.theirs));
  byId("mine").addEventListener("click", () => {
    service.version = service.theirs.version;
    save();
  });
  byId("use").addEventListener("click", async () => {
    if (dirty() && !(await save())) return;
    const answer = await send("PUT", "/v1/services/current", { id: service.id });
    if (!answer) return;
    if (answer.status === 204) {
      byId("current").hidden = false;
      message.textContent = "Pronto: o controle agora usa este culto.";
      reload();
    } else {
      message.textContent = problem(answer);
    }
  });
  byId("close").addEventListener("click", () => {
    if (!discard()) return;
    close();
    reload();
  });
  byId("remove").addEventListener("click", async () => {
    if (!confirm("Excluir este culto? Não dá para desfazer.")) return;
    const answer = await send("DELETE", "/v1/services/" + service.id);
    if (!answer) return;
    if (answer.status === 204 || answer.status === 404) {
      close();
      reload();
    } else {
      message.textContent = problem(answer);
    }
  });

  search.addEventListener("input", app.later(findSongs));
  window.addEventListener("beforeunload", (event) => {
    if (dirty()) event.preventDefault();
  });
  window.addEventListener("online", () => account.retry());
}
