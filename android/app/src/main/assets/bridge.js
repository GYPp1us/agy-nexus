(() => {
  if (window.__AGY_NEXUS_BRIDGE_INSTALLED__) return;
  window.__AGY_NEXUS_BRIDGE_INSTALLED__ = true;

  // 1. Force Windows host platform so vscode-uri parses C:\... paths properly on Android
  window.process = window.process || {};
  window.process.env = window.process.env || {};
  window.process.platform = 'win32';

  // 2. Dialog Bridge -> Native Android RemoteFilePickerDialog
  const pendingDialogs = new Map();
  let dialogSeq = 1;

  window.__agyNexusResolveDialog = (reqId, payloadJson) => {
    const entry = pendingDialogs.get(reqId);
    if (!entry) return;
    pendingDialogs.delete(reqId);
    try {
      const parsed = payloadJson ? JSON.parse(payloadJson) : null;
      entry.resolve(parsed);
    } catch {
      entry.resolve(null);
    }
  };

  function requestRemoteFolder(multi) {
    return new Promise((resolve) => {
      if (!window.__AgyNexusAndroid || typeof window.__AgyNexusAndroid.openFolderDialog !== 'function') {
        resolve(multi ? [] : undefined);
        return;
      }
      const reqId = String(dialogSeq++);
      pendingDialogs.set(reqId, { resolve });
      window.__AgyNexusAndroid.openFolderDialog(reqId, Boolean(multi));
    });
  }

  if (!window.dialog) {
    window.dialog = {
      showOpenDialog: () => requestRemoteFolder(false),
      showOpenMultipleFolderDialog: () => requestRemoteFolder(true),
    };
  }

  // 3. nativeStorage Bridge -> PC Daemon /_nexus/api/storage (app_storage.json sync)
  const storageListeners = new Set();
  if (!window.nativeStorage) {
    window.nativeStorage = {
      getItems: async () => {
        try {
          const res = await fetch('/_nexus/api/storage', { credentials: 'include' });
          if (!res.ok) return {};
          return await res.json();
        } catch {
          return {};
        }
      },
      updateItems: async (changes) => {
        try {
          await fetch('/_nexus/api/storage', {
            method: 'POST',
            credentials: 'include',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(changes || {}),
          });
          storageListeners.forEach((fn) => {
            try { fn(changes); } catch {}
          });
        } catch {}
      },
      onChanged: (handler) => {
        if (typeof handler === 'function') {
          storageListeners.add(handler);
          return () => storageListeners.delete(handler);
        }
        return () => {};
      },
    };
  }

  // 4. nativeNotifications Bridge -> Android System Notifications
  const notifClickListeners = new Set();
  if (!window.nativeNotifications) {
    window.nativeNotifications = {
      send: async (options) => {
        const title = options?.title || 'Antigravity';
        const body = options?.body || '';
        if (window.__AgyNexusAndroid?.notify) {
          window.__AgyNexusAndroid.notify(String(title), String(body));
        }
        return true;
      },
      openSystemPreferences: async () => {},
      onClicked: (handler) => {
        if (typeof handler === 'function') {
          notifClickListeners.add(handler);
          return () => notifClickListeners.delete(handler);
        }
        return () => {};
      },
    };
  }

  // 5. Tablet ergonomics CSS tweak
  try {
    const style = document.createElement('style');
    style.id = 'agy-nexus-tablet-css';
    style.textContent = `
      html, body { -webkit-tap-highlight-color: transparent; overscroll-behavior: none; }
      ::-webkit-scrollbar { width: 6px; height: 6px; }
    `;
    (document.head || document.documentElement).appendChild(style);
  } catch {}
})();
