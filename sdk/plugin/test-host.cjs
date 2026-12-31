// Standalone test host implementing the exact NERV external plugin UI + guide
// contract (nerv:init, MessageChannel, nerv:request, nerv:guide, nerv:guide-result,
// nerv:guide-cancel) with zero dependency on NERV core.
"use strict";

const VALID_STATUS = new Set([
  "success", "missing", "duplicate", "forbidden", "disabled",
  "cancelled", "timeout", "mismatch", "dirty", "hidden", "partial"
]);

function createLinkedPorts() {
  let closed = false;
  const hostPort = {
    onmessage: null,
    postMessage(msg) {
      if (closed) throw new Error("port_closed");
      queueMicrotask(() => {
        if (!closed && typeof guestPort.onmessage === "function") {
          guestPort.onmessage({ data: structuredClone(msg) });
        }
      });
    },
    close() { closed = true; hostPort.onmessage = null; guestPort.onmessage = null; }
  };
  const guestPort = {
    onmessage: null,
    postMessage(msg) {
      if (closed) throw new Error("port_closed");
      queueMicrotask(() => {
        if (!closed && typeof hostPort.onmessage === "function") {
          hostPort.onmessage({ data: structuredClone(msg) });
        }
      });
    },
    close() { closed = true; hostPort.onmessage = null; guestPort.onmessage = null; }
  };
  return { hostPort, guestPort, isClosed: () => closed };
}

function createStandalonePluginHost({
  featureId,
  version = "1.0.0",
  workspaceId = "ws-test",
  lang = "ko",
  revision = "rev-1",
  guideEnabled = true,
  onRead = async () => ({ name: workspaceId }),
  onCommand = async () => ({ ok: true })
}) {
  let seq = 0;
  let disposed = false;
  const instanceId = `standalone-${featureId}-${version}-${++seq}`;
  const { hostPort, guestPort, isClosed } = createLinkedPorts();
  const pending = new Map();

  hostPort.onmessage = async ({ data }) => {
    if (disposed || !data || typeof data !== "object") return;
    if (data.type === "nerv:guide-result") {
      const entry = pending.get(data.requestId);
      if (!entry) return; // Ignore late/unknown replies
      if (data.instanceId !== instanceId || data.pluginId !== featureId ||
          (version && data.pluginVersion && data.pluginVersion !== version)) {
        return; // Ignore wrong instance/version replies
      }
      clearTimeout(entry.timer);
      pending.delete(data.requestId);
      const status = VALID_STATUS.has(data.status) ? data.status : "mismatch";
      const fields = Array.isArray(data.fields)
        ? data.fields.map(s => (VALID_STATUS.has(s) ? s : "mismatch"))
        : null;
      entry.resolve({ status, fields, locale: data.locale || "" });
      return;
    }
    if (data.type === "nerv:request") {
      try {
        const result = data.method === "POST" ? await onCommand(data.body) : await onRead();
        if (!disposed) hostPort.postMessage({ id: data.id, ok: true, data: result });
      } catch (err) {
        if (!disposed) hostPort.postMessage({ id: data.id, ok: false, status: err?.status || 500, error: err?.message || "failed" });
      }
    }
  };

  return {
    instanceId,
    guestPort,
    isClosed,
    initMessage() {
      return {
        type: "nerv:init",
        featureId,
        workspaceId,
        lang,
        revision,
        version,
        instanceId,
        guideEnabled
      };
    },
    executeGuide(command, { timeoutMs = 2000, overrideInstanceId, overrideWorkspaceId, overrideVersion } = {}) {
      return new Promise(resolve => {
        if (disposed || !guideEnabled) {
          resolve({ status: "forbidden", fields: null });
          return;
        }
        const requestId = "sreq-" + (++seq);
        const timer = setTimeout(() => {
          if (!pending.has(requestId)) return;
          pending.delete(requestId);
          try { hostPort.postMessage({ type: "nerv:guide-cancel", requestId, instanceId }); } catch { /* ignore */ }
          resolve({ status: "timeout", fields: null });
        }, timeoutMs);
        pending.set(requestId, { resolve, timer });
        hostPort.postMessage({
          type: "nerv:guide",
          requestId,
          instanceId: overrideInstanceId ?? instanceId,
          commandId: "cmd-" + requestId,
          workspaceId: overrideWorkspaceId ?? workspaceId,
          pluginId: featureId,
          pluginVersion: overrideVersion ?? version,
          lang,
          command
        });
      });
    },
    cancelGuide() {
      try { hostPort.postMessage({ type: "nerv:guide-cancel", instanceId }); } catch { /* ignore */ }
      for (const [reqId, entry] of pending.entries()) {
        clearTimeout(entry.timer);
        pending.delete(reqId);
        entry.resolve({ status: "cancelled", fields: null });
      }
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      this.cancelGuide();
      hostPort.close();
    }
  };
}

module.exports = { createStandalonePluginHost };
