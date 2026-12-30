"use strict";

{
  const { byId, element } = app;
  const brazilian = (day) => day.split("-").reverse().join("/");

  const reload = app.pager({
    url: (offset) => `/v1/history?limit=20&offset=${offset}`,
    key: "history",
    list: byId("list"),
    more: byId("more"),
    status: byId("list-message"),
    empty: "Nada foi mostrado ainda.",
    account: () => account,
    row(found) {
      const li = element("li", "", "item");
      li.append(element("h2", brazilian(found.day)), element("p", found.title));
      const items = element("ol");
      items.append(
        ...found.items.map((item, index) => {
          const prefix = { bible: "Bíblia · ", announcement: "Aviso · " }[item.kind] ?? "";
          return element("li", `${index + 1}. ${prefix}${item.title}`);
        }),
      );
      li.append(items);
      return li;
    },
  });

  const account = app.start({
    view: byId("view"),
    shown: reload,
    failed: () => (byId("list-message").textContent = app.offline),
  });

  window.addEventListener("online", () => account.retry());
}
