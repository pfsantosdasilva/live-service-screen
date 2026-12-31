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
  const verse = byId("verse");
  const versePreview = byId("verse-preview");
  const verseMessage = byId("verse-message");
  const noticeTitle = byId("notice-title");
  const noticeText = byId("notice-text");
  const noticePreview = byId("notice-preview");
  const noticeTitleMessage = byId("notice-title-message");
  const noticeMessage = byId("notice-message");
  const newTitle = byId("new-title");
  const newDate = byId("new-date");
  const maxItems = 50;
  // What the server says is wrong with a passage, and how to say it here.
  const verseProblems = [
    ["unknown book", "Não conheço esse livro. Confira o nome."],
    ["chapter the book does not have", "Esse livro não tem esse capítulo."],
    ["verse the chapter does not have", "Esse capítulo não tem esse versículo."],
    ["goes backwards", "O último versículo vem antes do primeiro."],
    ["inside one chapter", "Escolha versículos de um só capítulo."],
    ["no text", "Esse versículo não tem texto nesta Bíblia."],
    ["choose a range", "Trecho grande demais. Escolha alguns versículos, como Salmo 119:1-20."],
    ["not a passage", "Escreva assim: João 3:16 ou Salmo 23."],
  ];
  let verseAsked = 0; // the last preview asked for
  let versePreviewed = ""; // its text, or null once the field was edited

  // What the server says is wrong with an announcement, and how to say it here.
  const noticeProblems = [
    ["text is empty", "Escreva o texto do aviso."],
    ["text is longer", "O texto é grande demais. Divida em dois avisos."],
    ["more than 20 slides", "São slides demais (o limite é 20). Divida em dois avisos."],
    ["word longer", "Há uma palavra ou link grande demais."],
  ];
  let noticeAsked = 0; // as for a passage
  let noticePreviewed = "";
  let editing = null; // the announcement that is in the form, of service.items

  let service = null; // the one in the editor: {id, version, items, saved, theirs}

  const values = () => ({
    title: title.value,
    date: date.value,
    items: service.items.map(({ id, kind, song_id, reference, announcement }) => {
      if (kind === "bible") return { id, reference };
      if (kind === "announcement") return { id, announcement };
      return { id, song_id };
    }),
  });
  const changed = () => service !== null && JSON.stringify(values()) !== service.saved;
  // An announcement that is still in the form is not in the order yet.
  const pending = () => editing !== null || (noticeTitle.value + noticeText.value).trim() !== "";
  const dirty = () => changed() || (service !== null && pending());
  const discard = () => !dirty() || confirm("Há alterações não salvas. Descartar?");

  const brazilian = (day) => day.split("-").reverse().join("/");

  // A day as a date field holds it, by the clock of this device.
  function isoDay(day) {
    const two = (n) => String(n).padStart(2, "0");
    return `${day.getFullYear()}-${two(day.getMonth() + 1)}-${two(day.getDate())}`;
  }

  // The coming Sunday, today if it is one.
  function nextSunday() {
    const day = new Date();
    day.setDate(day.getDate() + ((7 - day.getDay()) % 7));
    return isoDay(day);
  }

  function showCopy(open) {
    byId("copy-form").hidden = !open;
    byId("repeat").setAttribute("aria-expanded", String(open));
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
      if (!found.public_domain) {
        button.disabled = true;
        button.append(element("small", "Não confirmada: não aparece nas telas", "message"));
      }
      button.addEventListener("click", () => {
        add({ kind: "song", song_id: found.id, title: found.title }, message);
      });
      li.append(button);
      return li;
    },
  });

  // add puts a new item at the end of the order, and says so in note.
  function add(item, note) {
    if (service.items.length >= maxItems) {
      note.textContent = `Um culto tem no máximo ${maxItems} itens.`;
      return false;
    }
    service.items.push({ id: "", ...item });
    showItems();
    const added = item.kind === "song" ? "adicionada" : "adicionado";
    note.textContent = `“${item.title}” ${added} na posição ${service.items.length}.`;
    return true;
  }

  function clearVerse() {
    verseAsked++;
    versePreviewed = "";
    verse.value = verseMessage.textContent = "";
    versePreview.replaceChildren();
  }

  // previewVerse shows the slides of what is typed, or why there are none. It
  // returns the passage, or null. An answer to older text is dropped.
  async function previewVerse() {
    const mine = ++verseAsked;
    const at = account.turn();
    const target = service;
    const typed = verse.value.trim();
    versePreviewed = typed;
    if (!typed) {
      verseMessage.textContent = "";
      versePreview.replaceChildren();
      return null;
    }
    const answer = await request("POST", "/v1/bible/preview", { reference: typed });
    if (mine !== verseAsked || at !== account.turn() || target !== service) return null;
    if (answer.status === 401) {
      account.ended();
      return null;
    }
    if (answer.status !== 200 || !answer.data) {
      const error = answer.data?.error;
      const known = error?.code === "invalid_reference" && verseProblems.find(([part]) => error.message.includes(part));
      verseMessage.textContent = known ? known[1] : problem(answer);
      versePreview.replaceChildren();
      return null;
    }
    verseMessage.textContent = "";
    versePreview.replaceChildren(
      ...answer.data.slides.map((slide) => {
        const li = element("li", slide.text);
        li.prepend(element("small", slide.label));
        return li;
      }),
    );
    return answer.data;
  }

  function labelNotice() {
    byId("notice-heading").textContent = editing ? "Editar aviso" : "Adicionar aviso";
    byId("notice-add").textContent = editing ? "Atualizar aviso" : "Adicionar";
    byId("notice-cancel").hidden = !editing;
  }

  // fillNotice puts an announcement of the order into the form, or empties it.
  function fillNotice(item) {
    noticeAsked++;
    noticePreviewed = "";
    editing = item;
    noticeTitle.value = item?.announcement.title ?? "";
    noticeText.value = item?.announcement.text ?? "";
    noticeTitleMessage.textContent = noticeMessage.textContent = "";
    noticePreview.replaceChildren();
    labelNotice();
  }

  // Whether the form has words that would be lost.
  const typedNotice = () =>
    editing
      ? noticeTitle.value !== editing.announcement.title || noticeText.value !== editing.announcement.text
      : pending();

  function editNotice(item) {
    if (item !== editing && typedNotice() && !confirm("Descartar o aviso que está sendo escrito?")) return;
    fillNotice(item);
    previewNotice();
    noticeTitle.focus();
  }

  // previewNotice is previewVerse for the text of an announcement. It returns
  // the slides, or null.
  async function previewNotice() {
    const mine = ++noticeAsked;
    const at = account.turn();
    const target = service;
    const text = noticeText.value;
    noticePreviewed = text;
    if (!text.trim()) {
      noticeMessage.textContent = "";
      noticePreview.replaceChildren();
      return null;
    }
    const answer = await request("POST", "/v1/songs/preview", { lyrics: text, announcement: true });
    if (mine !== noticeAsked || at !== account.turn() || target !== service) return null;
    if (answer.status === 401) {
      account.ended();
      return null;
    }
    if (answer.status !== 200 || !answer.data) {
      const error = answer.data?.error;
      const known =
        error?.code === "invalid_announcement" && noticeProblems.find(([part]) => error.message.includes(part));
      noticeMessage.textContent = known ? known[1] : problem(answer);
      noticePreview.replaceChildren();
      return null;
    }
    noticeMessage.textContent = "";
    noticePreview.replaceChildren(...answer.data.slides.map((slide) => element("li", slide.text)));
    return answer.data.slides;
  }

  // titleProblem says why the title cannot be used, or nothing.
  function titleProblem(typed) {
    if (!typed) return "Escreva um título para o aviso.";
    // The server counts bytes, and an accented letter takes two.
    return new TextEncoder().encode(typed).length > 200 ? "O título é grande demais." : "";
  }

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
        const prefix = { bible: "Bíblia · ", announcement: "Aviso · " }[item.kind] ?? "";
        const name = prefix + item.title;
        li.append(element("p", `${index + 1}. ${name}${count}`));
        if (item.public_domain === false) {
          li.append(element("p", "Não confirmada: não aparece nas telas", "message"));
        }
        const actions = element("div", "", "actions");
        const button = (text, label, run, disabled) => {
          const made = element("button", text);
          made.setAttribute("aria-label", `${label}: ${name}`);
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
        if (item.kind === "announcement") button("Editar", "Editar", () => editNotice(item));
        button("Remover", "Remover", () => {
          if (item === editing) fillNotice(null);
          service.items.splice(index, 1);
          showItems();
        });
        li.append(actions);
        return li;
      }),
    );
    if (!service.items.length) items.append(element("li", "Nada ainda.", "hint"));
  }

  // show puts a saved service into the editor.
  function show(saved) {
    service = { id: saved.id, version: saved.version, items: saved.items.map((item) => ({ ...item })) };
    title.value = saved.title;
    date.value = saved.date;
    service.saved = JSON.stringify(values());
    byId("current").hidden = !saved.current;
    conflict.hidden = true;
    message.textContent = verseMessage.textContent = "";
    // The form keeps its words, tied to the same item if it is still there.
    if (editing) {
      editing = service.items.find((item) => item.id !== "" && item.id === editing.id) ?? null;
      labelNotice();
    }
    showItems();
    browse.hidden = true;
    edit.hidden = false;
  }

  function close() {
    fillNotice(null);
    showCopy(false);
    service = null;
    edit.hidden = true;
    browse.hidden = false;
  }

  function enter(saved) {
    search.value = "";
    clearVerse();
    fillNotice(null);
    showCopy(false);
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
    // A new item has no id yet: after saving it is found by its position.
    const at = service.items.indexOf(editing);
    const answer = await send("PUT", "/v1/services/" + service.id, { version: service.version, ...values() });
    if (!answer) return false;
    if (answer.status === 200) {
      show(answer.data);
      if (at >= 0) {
        editing = service.items[at];
        labelNotice();
      }
      message.textContent = typedNotice() ? "Salvo, mas sem o que está no formulário do aviso." : "Salvo.";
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
    if (changed() && !(await save())) return;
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
  byId("repeat").addEventListener("click", () => {
    byId("copy-title").value = JSON.parse(service.saved).title;
    byId("copy-date").value = isoDay(new Date());
    showCopy(true);
    byId("copy-title").focus();
  });
  byId("copy-cancel").addEventListener("click", () => showCopy(false));
  byId("copy-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    // The copy is of what is saved.
    if (!discard()) return;
    const answer = await send("POST", `/v1/services/${service.id}/copy`, {
      title: byId("copy-title").value,
      date: byId("copy-date").value,
    });
    if (!answer) return;
    if (answer.status !== 201) {
      message.textContent = problem(answer);
      return;
    }
    reload();
    enter(answer.data);
    message.textContent = "Cópia criada. Agora você está editando o culto novo.";
    message.scrollIntoView({ block: "center" });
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

  byId("notice-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    const button = byId("notice-add");
    if (button.disabled || !service) return;
    const target = editing;
    noticeTitleMessage.textContent = titleProblem(noticeTitle.value.trim());
    button.disabled = true;
    const slides = await previewNotice();
    button.disabled = false;
    // Read again: the form may have been used while the answer was on its way.
    const heading = noticeTitle.value.trim();
    noticeTitleMessage.textContent = titleProblem(heading);
    if (!noticeText.value.trim()) noticeMessage.textContent = "Escreva o texto do aviso.";
    if (!slides || noticeTitleMessage.textContent || editing !== target) return;
    const announcement = { title: heading, text: noticeText.value };
    const item = { kind: "announcement", announcement, title: heading, slides: slides.length };
    if (target) {
      Object.assign(target, item);
      fillNotice(null);
      showItems();
      noticeMessage.textContent = `“${heading}” atualizado.`;
    } else if (add(item, noticeMessage)) {
      const added = noticeMessage.textContent;
      fillNotice(null);
      noticeMessage.textContent = added;
    }
  });
  byId("notice-cancel").addEventListener("click", () => fillNotice(null));
  const previewNoticeLater = app.later(() => {
    if (service && noticeText.value !== noticePreviewed) previewNotice();
  }, 500);
  noticeText.addEventListener("input", () => {
    noticeAsked++;
    noticePreviewed = null;
    noticeMessage.textContent = "";
    previewNoticeLater();
  });
  noticeTitle.addEventListener("input", () => (noticeTitleMessage.textContent = ""));
  byId("verse-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    const button = byId("verse-add");
    if (button.disabled || !service) return;
    button.disabled = true;
    const passage = await previewVerse();
    button.disabled = false;
    if (!passage) return;
    const item = { kind: "bible", reference: passage.reference, title: passage.reference };
    if (!add({ ...item, slides: passage.slides.length }, verseMessage)) return;
    verse.value = versePreviewed = "";
    versePreview.replaceChildren();
  });
  // Not for text already asked for, as by Enter: that would drop its answer, or
  // wipe the word that it was added.
  const previewLater = app.later(() => {
    if (service && verse.value.trim() !== versePreviewed) previewVerse();
  }, 500);
  verse.addEventListener("input", () => {
    // What was shown or being asked is for other text.
    verseAsked++;
    versePreviewed = null;
    verseMessage.textContent = "";
    previewLater();
  });
  search.addEventListener("input", app.later(findSongs));
  window.addEventListener("beforeunload", (event) => {
    if (dirty()) event.preventDefault();
  });
  window.addEventListener("online", () => account.retry());
}
