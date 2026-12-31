"use strict";

{
  const { byId, request, element, problem } = app;
  const browse = byId("browse");
  const edit = byId("edit");
  const search = byId("search");
  const fields = byId("fields");
  const title = byId("title");
  const author = byId("author");
  const lyrics = byId("lyrics");
  const translator = byId("translator");
  const source = byId("source");
  const publicDomain = byId("public-domain");
  const message = byId("message");
  const conflict = byId("conflict");
  const preview = byId("preview");

  let song = null; // the one in the editor: {id, version, saved, theirs}
  let previews = 0;

  const values = () => ({
    title: title.value,
    author: author.value,
    translator: translator.value,
    source: source.value,
    lyrics: lyrics.value,
    public_domain: publicDomain.checked,
  });
  const dirty = () => song !== null && JSON.stringify(values()) !== song.saved;
  const discard = () => !dirty() || confirm("Há alterações não salvas. Descartar?");

  const reload = app.pager({
    url: (offset) => `/v1/songs?limit=50&offset=${offset}&q=${encodeURIComponent(search.value.trim())}`,
    key: "songs",
    list: byId("list"),
    more: byId("more"),
    status: byId("list-message"),
    empty: "Nenhuma música encontrada.",
    account: () => account,
    row(found) {
      const li = element("li");
      const button = element("button", found.title, "row");
      if (found.author) button.append(element("small", found.author));
      if (!found.public_domain) button.append(element("small", "Não confirmada: não aparece nas telas", "message"));
      button.addEventListener("click", () => open(found.id));
      li.append(button);
      return li;
    },
  });

  const account = app.start({
    view: byId("view"),
    shown: reload,
    failed: () => (message.textContent = byId("list-message").textContent = app.offline),
    canLogOut: discard,
    left: close,
  });

  function fill(saved) {
    title.value = saved.title;
    author.value = saved.author;
    translator.value = saved.translator;
    source.value = saved.source;
    lyrics.value = saved.lyrics;
    publicDomain.checked = saved.public_domain;
  }

  // show puts a saved song, or an empty one, into the editor.
  function show(saved) {
    song = { id: saved?.id, version: saved?.version };
    fill(saved || { title: "", author: "", translator: "", source: "", lyrics: "", public_domain: false });
    song.saved = JSON.stringify(values());
    byId("edit-heading").textContent = saved ? "Editar música" : "Nova música";
    byId("remove").hidden = !saved;
    conflict.hidden = true;
    message.textContent = "";
    browse.hidden = true;
    edit.hidden = false;
    showPreview();
    window.scrollTo(0, 0);
  }

  function close() {
    song = null;
    edit.hidden = true;
    browse.hidden = false;
  }

  async function open(id) {
    const at = account.turn();
    byId("list-message").textContent = "Abrindo…";
    const answer = await request("GET", "/v1/songs/" + encodeURIComponent(id));
    if (at !== account.turn()) return;
    if (answer.status === 401) return account.ended();
    byId("list-message").textContent = answer.status === 200 ? "" : problem(answer);
    if (answer.status === 200 && discard()) show(answer.data);
  }

  async function showPreview() {
    const mine = ++previews;
    const at = account.turn();
    const answer = await request("POST", "/v1/songs/preview", { lyrics: lyrics.value });
    if (mine !== previews || at !== account.turn()) return;
    if (answer.status === 401) return account.ended();
    const note = byId("preview-message");
    if (answer.status !== 200 || !answer.data) {
      note.textContent = problem(answer);
      return;
    }
    preview.replaceChildren(
      ...answer.data.slides.map((slide) => {
        const li = element("li", slide.text);
        if (slide.label) li.prepend(element("small", slide.label));
        return li;
      }),
    );
    note.textContent = answer.data.slides.length ? "" : "Sem slides ainda.";
  }

  // send does one change with the form locked, so that nothing is typed or
  // tapped while it is on its way. It returns null if the answer is not wanted.
  async function send(method, url, body) {
    const at = account.turn();
    const target = song;
    fields.disabled = true;
    message.textContent = "Enviando…";
    const answer = await request(method, url, body);
    fields.disabled = false;
    message.textContent = "";
    if (at !== account.turn() || target !== song) return null;
    if (answer.status === 401) {
      account.ended();
      return null;
    }
    return answer;
  }

  async function save() {
    conflict.hidden = true;
    const body = values();
    if (song.id) body.version = song.version;
    const answer = await send(song.id ? "PUT" : "POST", "/v1/songs" + (song.id ? "/" + song.id : ""), body);
    if (!answer) return;
    if (answer.status === 200 || answer.status === 201) {
      show(answer.data);
      message.textContent = "Salvo.";
      reload();
    } else if (answer.data?.error?.code === "stale_version") {
      song.theirs = answer.data.song;
      conflict.hidden = false;
    } else if (answer.status === 404) {
      // Deleted elsewhere: the next save creates it again.
      song.id = undefined;
      song.saved = "";
      byId("remove").hidden = true;
      message.textContent = "Outra pessoa apagou esta música. Toque em Salvar para criá-la de novo.";
    } else {
      message.textContent = problem(answer);
    }
  }

  byId("form").addEventListener("submit", (event) => {
    event.preventDefault();
    if (song && !fields.disabled) save();
  });
  byId("theirs").addEventListener("click", () => show(song.theirs));
  byId("mine").addEventListener("click", () => {
    song.version = song.theirs.version;
    save();
  });
  byId("new").addEventListener("click", () => show(null));
  byId("close").addEventListener("click", () => {
    if (!discard()) return;
    close();
    reload();
  });
  byId("remove").addEventListener("click", async () => {
    if (!confirm("Excluir esta música? Não dá para desfazer.")) return;
    const answer = await send("DELETE", "/v1/songs/" + song.id);
    if (!answer) return;
    if (answer.status === 204 || answer.status === 404) {
      close();
      reload();
    } else {
      message.textContent = problem(answer);
    }
  });

  search.addEventListener("input", app.later(reload));
  lyrics.addEventListener("input", app.later(showPreview, 400));
  window.addEventListener("beforeunload", (event) => {
    if (dirty()) event.preventDefault();
  });
  window.addEventListener("online", () => account.retry());
}
