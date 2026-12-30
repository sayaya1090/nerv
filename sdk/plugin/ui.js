// Runs only inside the sandboxed external frame. The host owns authorization.
function connectPlugin(win, root, release, messages, mount) {
  let dispose = () => {};
  function init(event) {
    const msg = event.data;
    if (event.source !== win.parent || win.parent === win || msg?.type !== "nerv:init" ||
        msg.featureId !== release.id || !msg.workspaceId || !msg.revision || event.ports?.length !== 1) return;
    dispose();
    const port = event.ports[0];
    const pending = new Map(), cleanups = [];
    let seq = 0, live = true;
    const lang = String(msg.lang).startsWith("ko") ? "ko" : "en";
    root.lang = lang;
    const t = key => messages[lang]?.[key] ?? messages.en?.[key] ?? key;
    const onCleanup = fn => {
      if (typeof fn !== "function") throw Error("invalid_cleanup");
      if (live) cleanups.push(fn);
      else fn();
    };
    const close = () => {
      if (!live) return;
      live = false;
      port.onmessage = null;
      port.close();
      for (const item of pending.values()) {
        clearTimeout(item.timer);
        item.reject(Error("disposed"));
      }
      pending.clear();
      for (const fn of cleanups.reverse()) {
        try { fn(); } catch { /* Continue cleaning independent resources. */ }
      }
      root.replaceChildren();
    };
    dispose = close;
    port.onmessage = ({data}) => {
      const item = pending.get(data?.id);
      if (!live || !item) return;
      pending.delete(data.id);
      clearTimeout(item.timer);
      if (data.ok === true) item.resolve(data.data);
      else item.reject(Object.assign(Error(data.error || "request_failed"), {status: data.status}));
    };
    function request(operation, body) {
      return new Promise((resolve, reject) => {
        if (!live) throw Error("disposed");
        if (operation === "command" && !release.command) throw Error("undeclared_command");
        const id = ++seq;
        const timer = setTimeout(() => { pending.delete(id); reject(Error("timeout")); }, 5000);
        pending.set(id, {resolve, reject, timer});
        try {
          port.postMessage({type:"nerv:request", id, path:"/api/packages/" + release.id + "/" + operation,
            method:operation === "read" ? "GET" : "POST", body});
        } catch (err) {
          clearTimeout(timer);
          pending.delete(id);
          reject(err);
        }
      });
    }
    const view = root.ownerDocument.createElement("section");
    root.replaceChildren(view);
    function mountFailed() {
      if (!live) return;
      try { port.postMessage({type:"nerv:mount-failed"}); } finally { close(); }
    }
    try {
      Promise.resolve(mount(view, {read:() => request("read"), command:body => request("command",body),
        lang, t, onCleanup})).then(fn => { if (fn) onCleanup(fn); }).catch(mountFailed);
    } catch { mountFailed(); }
  }
  win.addEventListener("message", init);
  const stop = () => {
    win.removeEventListener("message", init);
    win.removeEventListener("pagehide", stop);
    dispose();
  };
  win.addEventListener("pagehide", stop);
  return stop;
}
