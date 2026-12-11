(() => {
  "use strict";

  const root = document.querySelector(".api");
  if (!root) return;
  document.documentElement.classList.add("js");

  const live = root.hasAttribute("data-live");
  const placeholder = "https://asura.example.com";
  let origin = placeholder;
  let key = "";

  if (live) {
    origin = location.origin + location.pathname.replace(/\/api\/docs\/?$/, "");
    for (const node of document.querySelectorAll("[data-origin]")) node.textContent = origin;
  }

  const narrow = matchMedia("(max-width: 860px)");
  const groups = root.querySelector(".api-nav-groups");
  const fitNavigation = () => { groups.open = !narrow.matches; };
  narrow.addEventListener("change", fitNavigation);
  fitNavigation();

  const filter = document.getElementById("api-filter");
  filter.addEventListener("input", () => {
    const words = filter.value.toLowerCase().split(/\s+/).filter(Boolean);
    let matches = 0;
    if (words.length) groups.open = true;
    for (const group of root.querySelectorAll("[data-group]")) {
      let visible = 0;
      for (const entry of group.querySelectorAll("[data-entry]")) {
        entry.hidden = !words.every((word) => entry.dataset.entry.includes(word));
        if (!entry.hidden) visible++;
      }
      group.hidden = visible === 0;
      matches += visible;
    }
    root.querySelector(".api-nav-empty").hidden = matches > 0;
  });

  const links = new Map();
  for (const link of root.querySelectorAll(".api-nav a")) links.set(link.hash.slice(1), link);
  let current;
  const observer = new IntersectionObserver((entries) => {
    for (const entry of entries) {
      if (!entry.isIntersecting) continue;
      current?.removeAttribute("aria-current");
      current = links.get(entry.target.id);
      current.setAttribute("aria-current", "location");
      if (!narrow.matches) current.scrollIntoView({ block: "nearest" });
    }
  }, { rootMargin: "-15% 0px -80%" });
  for (const id of links.keys()) {
    const section = document.getElementById(id);
    if (section && !section.classList.contains("api-group")) observer.observe(section);
  }

  root.addEventListener("click", async (event) => {
    const copy = event.target.closest(".copy");
    if (copy) {
      let label = "Copied";
      try {
        await navigator.clipboard.writeText(copy.closest("figure").querySelector("code").textContent);
      } catch {
        label = "Copy failed";
      }
      copy.textContent = label;
      setTimeout(() => { copy.textContent = "Copy"; }, 1500);
      return;
    }
    const attempt = event.target.closest(".try");
    if (attempt) openTester(attempt.dataset.operation);
  });

  const operations = new Map(JSON.parse(document.getElementById("api-operations").textContent).map((op) => [op.id, op]));
  const tester = root.querySelector(".tester");
  const form = tester.querySelector(".tester-fields");
  const command = tester.querySelector(".tester-command");
  const result = tester.querySelector(".tester-result");
  const send = tester.querySelector(".send");
  let operation;
  let request;

  function field(label, hint, control, wide = true) {
    const wrapper = document.createElement("label");
    wrapper.classList.toggle("wide", wide);
    wrapper.append(label);
    if (hint) {
      const note = document.createElement("span");
      note.textContent = hint;
      wrapper.append(note);
    }
    wrapper.append(control);
    form.append(wrapper);
    return control;
  }

  function textInput(name, value) {
    const input = document.createElement("input");
    input.name = name;
    input.value = value;
    input.autocomplete = "off";
    input.spellcheck = false;
    return input;
  }

  function buildForm() {
    form.replaceChildren();
    if (!live) field("Server", "", textInput("origin", origin));
    if (operation.header && live) {
      const input = field(operation.header, operation.optional ? "Only for a protected page" : "", textInput("key", operation.header === "X-API-Key" ? key : ""));
      input.type = "password";
    }
    for (const parameter of operation.parameters ?? []) {
      let control;
      if (parameter.enum) {
        control = document.createElement("select");
        if (!parameter.required) control.append(new Option("", ""));
        for (const value of parameter.enum) control.append(new Option(value, value));
      } else {
        control = textInput("", parameter.in === "path" ? parameter.example ?? "" : "");
        if (parameter.example) control.placeholder = parameter.example;
      }
      control.name = `${parameter.in}:${parameter.name}`;
      control.required = Boolean(parameter.required);
      field(parameter.name, parameter.description, control, control.required);
    }
    if (operation.body) {
      const body = document.createElement("textarea");
      body.name = "body";
      body.value = operation.body;
      body.spellcheck = false;
      field("Body", "", body);
    }
    result.hidden = true;
    update();
  }

  function value(name) {
    return form.querySelector(`[name="${CSS.escape(name)}"]`)?.value ?? "";
  }

  function compose() {
    const base = (live ? origin : value("origin") || placeholder).replace(/\/+$/, "");
    let path = operation.path;
    const query = new URLSearchParams();
    for (const parameter of operation.parameters ?? []) {
      const entered = value(`${parameter.in}:${parameter.name}`).trim();
      if (parameter.in === "path") path = path.replace(`{${parameter.name}}`, encodeURIComponent(entered));
      else if (entered) query.set(parameter.name, entered);
    }
    const search = query.toString();
    return { url: base + path + (search ? `?${search}` : ""), body: operation.body ? value("body") : undefined };
  }

  function quote(text) {
    return `'${text.replaceAll("'", "'\\''")}'`;
  }

  function update() {
    const { url, body } = compose();
    const lines = [`curl ${operation.stream ? "-N " : ""}${operation.method === "GET" ? "" : `-X ${operation.method} `}${quote(url)}`];
    const secret = { "X-API-Key": "$ASURA_KEY", "X-Agent-Token": "$ASURA_AGENT_TOKEN", "X-Status-Page-Password": "$ASURA_PAGE_PASSWORD" }[operation.header];
    if (secret && (!operation.optional || value("key"))) lines.push(`-H "${operation.header}: ${secret}"`);
    if (body !== undefined) lines.push(`-H 'Content-Type: application/json'`, `-d ${quote(body)}`);
    command.textContent = lines.join(" \\\n  ");
  }

  function openTester(id) {
    request?.abort();
    operation = operations.get(id);
    tester.querySelector("h2").textContent = operation.summary;
    const method = tester.querySelector(".method");
    method.textContent = operation.method;
    method.className = `method m-${operation.method.toLowerCase()}`;
    tester.querySelector(".tester-route code").textContent = operation.path;
    if (send) {
      send.hidden = Boolean(operation.stream);
      send.disabled = false;
      send.textContent = operation.method === "DELETE" ? "Send delete request" : "Send request";
      send.classList.toggle("danger", operation.method === "DELETE");
    }
    buildForm();
    tester.showModal();
    form.querySelector("input, select, textarea")?.focus();
  }

  form.addEventListener("input", (event) => {
    if (event.target.name === "key" && operation.header === "X-API-Key") key = event.target.value;
    if (event.target.name === "origin") origin = event.target.value;
    update();
  });
  form.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && event.target.tagName !== "TEXTAREA") {
      event.preventDefault();
      send?.focus();
    }
  });
  tester.querySelector(".reset").addEventListener("click", buildForm);
  tester.addEventListener("click", (event) => { if (event.target === tester) tester.close(); });
  tester.addEventListener("close", () => request?.abort());
  addEventListener("pagehide", () => {
    key = "";
    form.replaceChildren();
    tester.close();
  });

  send?.addEventListener("click", async () => {
    const invalid = form.querySelector(":invalid");
    if (invalid) {
      invalid.reportValidity();
      return;
    }
    const { url, body } = compose();
    const headers = {};
    if (operation.header && value("key")) headers[operation.header] = value("key");
    if (body !== undefined) headers["Content-Type"] = "application/json";
    request = new AbortController();
    send.disabled = true;
    result.hidden = false;
    const status = result.querySelector(".tester-status");
    const output = result.querySelector("code");
    status.textContent = "Sending";
    status.className = "tester-status";
    output.textContent = "";
    const started = performance.now();
    try {
      const response = await fetch(url, { method: operation.method, headers, body, credentials: "omit", signal: request.signal });
      const text = await response.text();
      status.textContent = `${response.status} ${response.statusText} in ${Math.round(performance.now() - started)} ms`;
      status.classList.add("status", `s-${String(response.status)[0]}`);
      output.textContent = pretty(text) || "The response has no body.";
    } catch (error) {
      if (error.name === "AbortError") return;
      status.textContent = "No response";
      output.textContent = "The server could not be reached.";
    } finally {
      send.disabled = false;
    }
    result.scrollIntoView({ block: "nearest" });
  });

  function pretty(text) {
    try {
      return JSON.stringify(JSON.parse(text), null, 2);
    } catch {
      return text;
    }
  }
})();
