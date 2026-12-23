(() => {
  "use strict";

  const menu = document.getElementById("menu");
  menu.addEventListener("click", (event) => {
    if (event.target.closest("a")) menu.hidePopover();
  });
  matchMedia("(min-width: 60rem)").addEventListener("change", () => menu.hidePopover());

  function button(label, className) {
    const element = document.createElement("button");
    element.type = "button";
    element.className = className;
    element.textContent = label;
    return element;
  }

  for (const block of document.querySelectorAll("div.highlighter-rouge")) block.append(button("Copy", "copy"));

  document.addEventListener("click", async (event) => {
    const copy = event.target.closest(".copy");
    if (!copy) return;
    let label = "Copied";
    try {
      await navigator.clipboard.writeText(copy.closest(".highlighter-rouge, .code").querySelector("code").textContent);
    } catch {
      label = "Copy failed";
    }
    copy.textContent = label;
    setTimeout(() => { copy.textContent = "Copy"; }, 1500);
  });

  for (const heading of document.querySelectorAll(".prose :is(h2, h3, h4)[id], .api-section h2, .api-group > header h2, .api-op h3")) {
    const link = document.createElement("a");
    link.className = "anchor";
    link.href = `#${heading.id || heading.closest("article, section").id}`;
    link.textContent = "#";
    link.setAttribute("aria-label", "Link to this section");
    heading.append(link);
  }

  // Marks the link of the section being read in a list of the page's sections.
  const track = document.querySelector("[data-track]");
  if (track) {
    const sections = [...track.querySelectorAll('a[href^="#"]')].map((link) => ({ link, target: document.getElementById(link.hash.slice(1)) }));
    let current;
    let queued = false;
    const update = () => {
      queued = false;
      const atEnd = innerHeight + scrollY >= document.documentElement.scrollHeight - 2;
      const section = atEnd && scrollY > 0 ? sections.at(-1) : sections.findLast(({ target }) => target.getBoundingClientRect().top < 140);
      if (section?.link === current) return;
      current?.removeAttribute("aria-current");
      current = section?.link;
      current?.setAttribute("aria-current", "location");
      if (getComputedStyle(track).position === "sticky") current?.scrollIntoView({ block: "nearest" });
    };
    addEventListener("scroll", () => {
      if (!queued) requestAnimationFrame(update);
      queued = true;
    }, { passive: true });
    update();
  }

  const search = document.querySelector(".search");
  if (!search) return;
  const input = search.querySelector("input");
  const message = search.querySelector("p");
  const list = search.querySelector("ul");
  let index;

  async function open() {
    if (search.open) return;
    search.showModal();
    input.select();
    if (index) return;
    try {
      const response = await fetch(search.dataset.index);
      if (!response.ok) throw new Error(response.statusText);
      index = await response.json();
      show();
    } catch {
      say("The search index could not be loaded.");
    }
  }

  function say(text) {
    message.textContent = text;
    message.hidden = !text;
  }

  function score(entry, words) {
    const title = entry.title.toLowerCase();
    const all = `${title} ${entry.page} ${entry.text}`.toLowerCase();
    if (!words.every((word) => all.includes(word))) return 0;
    return 1 + words.filter((word) => title.includes(word)).length * 2 + (title.startsWith(words[0]) ? 1 : 0);
  }

  function excerpt(text, words) {
    const at = Math.max(0, Math.min(...words.map((word) => text.toLowerCase().indexOf(word)).filter((i) => i >= 0), text.length) - 40);
    const start = at && at < text.length - 40 ? text.indexOf(" ", at) + 1 : 0;
    return (start ? "… " : "") + text.slice(start, start + 140);
  }

  function show() {
    if (!index) return;
    const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
    const found = words.length ? index
      .map((entry) => ({ entry, score: score(entry, words) }))
      .filter((match) => match.score)
      .sort((a, b) => b.score - a.score)
      .slice(0, 20) : [];
    list.replaceChildren(...found.map(({ entry }) => {
      const link = document.createElement("a");
      link.href = entry.url;
      const title = document.createElement("strong");
      title.textContent = entry.title;
      const page = document.createElement("span");
      page.textContent = entry.page;
      const text = document.createElement("small");
      text.textContent = excerpt(entry.text, words);
      link.append(title, page, text);
      const item = document.createElement("li");
      item.append(link);
      return item;
    }));
    say(words.length && !found.length ? "Nothing found." : "");
  }

  document.querySelector(".search-open").addEventListener("click", open);
  document.addEventListener("keydown", (event) => {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k") {
      event.preventDefault();
      open();
    }
  });
  input.addEventListener("input", show);
  search.addEventListener("click", (event) => {
    if (event.target === search || event.target.closest("a")) search.close();
  });
  search.addEventListener("keydown", (event) => {
    const links = [...list.querySelectorAll("a")];
    const at = links.indexOf(document.activeElement);
    if (event.key === "Enter" && event.target === input) {
      event.preventDefault();
      links[0]?.click();
    } else if (event.key === "ArrowDown") {
      event.preventDefault();
      links[at + 1]?.focus();
    } else if (event.key === "ArrowUp" && at >= 0) {
      event.preventDefault();
      (links[at - 1] ?? input).focus();
    }
  });
})();
