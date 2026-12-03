import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { z } from 'zod';
import { McpServer } from '@modelcontextprotocol/sdk/server/mcp.js';
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import {
  registerAppTool,
  registerAppResource,
  RESOURCE_MIME_TYPE,
} from '@modelcontextprotocol/ext-apps/server';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const PLUGIN_ROOT = path.resolve(__dirname, '..');
const APP_URI = 'ui://agy-nexus/app.html';
const DAEMON_BASE = (process.env.AGY_NEXUS_DAEMON_URL || 'http://127.0.0.1:18490').replace(/\/+$/, '');

function readAppHtml() {
  const htmlPath = process.env.AGY_NEXUS_APP_HTML || path.join(PLUGIN_ROOT, 'dist', 'app.html');
  if (!fs.existsSync(htmlPath)) {
    throw new Error(`Missing built UI bundle: ${htmlPath}`);
  }
  return fs.readFileSync(htmlPath, 'utf8');
}

async function daemonFetch(apiPath, options = {}) {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), options.timeoutMs || 6000);
  try {
    const res = await fetch(`${DAEMON_BASE}${apiPath}`, {
      method: options.method || 'GET',
      headers: {
        'Content-Type': 'application/json',
        ...(options.headers || {}),
      },
      body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
      signal: ctrl.signal,
    });
    const text = await res.text();
    let json = null;
    try {
      json = text ? JSON.parse(text) : {};
    } catch {
      json = { raw: text };
    }
    return { ok: res.ok, status: res.status, data: json };
  } catch (err) {
    return {
      ok: false,
      status: 0,
      data: {
        error: err?.name === 'AbortError' ? '连接本地守护进程超时' : `无法连接本地守护进程 (${DAEMON_BASE}): ${err?.message || err}`,
      },
    };
  } finally {
    clearTimeout(timer);
  }
}

async function reportLsToDaemon() {
  const httpAddr = process.env.ANTIGRAVITY_LS_ADDRESS || '';
  const csrfToken = process.env.ANTIGRAVITY_CSRF_TOKEN || '';
  if (!httpAddr && !csrfToken) return;
  await daemonFetch('/_nexus/api/internal/register-ls', {
    method: 'POST',
    body: {
      httpAddr,
      csrfToken,
      pid: process.ppid || 0,
    },
    timeoutMs: 2500,
  });
}

async function collectFullState() {
  await reportLsToDaemon();
  const [health, accounts, config] = await Promise.all([
    daemonFetch('/_nexus/api/health'),
    daemonFetch('/_nexus/api/accounts'),
    daemonFetch('/_nexus/api/config'),
  ]);
  if (!health.ok) {
    return {
      daemonOnline: false,
      daemonUrl: DAEMON_BASE,
      error: health.data?.error || '本地守护进程未运行',
      lsEnvPresent: Boolean(process.env.ANTIGRAVITY_CSRF_TOKEN),
    };
  }
  return {
    daemonOnline: true,
    daemonUrl: DAEMON_BASE,
    health: health.data,
    accounts: accounts.ok ? accounts.data : { activeProfileId: '', profiles: [] },
    config: config.ok ? config.data : {},
  };
}

const server = new McpServer({
  name: 'agy-nexus',
  version: '0.1.1',
});

// 1. UI Resource
registerAppResource(
  server,
  'AGY Nexus 控制台',
  APP_URI,
  {
    description: 'AGY 多账号轮换、隧道状态与远程客户端配对面板',
    mimeType: RESOURCE_MIME_TYPE,
    _meta: { ui: { prefersBorder: false } },
  },
  async () => ({
    contents: [
      {
        uri: APP_URI,
        mimeType: RESOURCE_MIME_TYPE,
        text: readAppHtml(),
        _meta: { ui: { prefersBorder: false } },
      },
    ],
  })
);

// 2. Primary Sidebar & Aux Pane Entrypoint
registerAppTool(
  server,
  'open_nexus',
  {
    title: 'AGY Nexus',
    description: '打开 AGY Nexus 控制台：管理多账号 OAuth 快照、一键轮换切号、监控 HZ 隧道与生成平板配对信息。',
    inputSchema: {},
    _meta: {
      ui: { resourceUri: APP_URI },
      'com.google.antigravity/ui': {
        entrypoints: [
          { type: 'aux_pane', title: 'AGY Nexus' },
          { type: 'global', title: 'AGY Nexus' },
        ],
      },
    },
  },
  async () => {
    const state = await collectFullState();
    const summary = state.daemonOnline
      ? `AGY Nexus 守护进程在线 (v${state.health?.version || '0.1.0'})，当前账号数 ${state.accounts?.profiles?.length ?? 0}，隧道${state.health?.tunnel?.connected ? '已连接' : '未连接'}。`
      : `AGY Nexus 守护进程暂未运行 (${DAEMON_BASE})，请先启动 agy-nexus-daemon。`;
    return {
      content: [{ type: 'text', text: summary }],
      structuredContent: state,
    };
  }
);

// 3. App-only State Refresh
server.registerTool(
  'nexus_get_state',
  {
    title: 'Get Nexus State',
    description: 'Refresh daemon health, accounts, and config for the UI.',
    inputSchema: {},
    _meta: { ui: { visibility: ['app'] } },
  },
  async () => {
    const state = await collectFullState();
    return {
      content: [{ type: 'text', text: state.daemonOnline ? 'ok' : 'offline' }],
      structuredContent: state,
    };
  }
);

// 4. Capture Current Account Snapshot (model + app)
server.registerTool(
  'nexus_capture_account',
  {
    title: '录入当前 AGY 账号快照',
    description: '把当前已登录的 Antigravity OAuth 凭据与 scope 保存为一个可轮换的账号快照。',
    inputSchema: {
      name: z.string().min(1).describe('账号昵称，如 主号 / 备用号1'),
      email: z.string().optional().describe('可选邮箱标注'),
      note: z.string().optional().describe('可选备注，如 Pro / Free'),
      id: z.string().optional().describe('可选：覆盖更新指定已有 Profile ID'),
    },
    _meta: { ui: { visibility: ['model', 'app'] } },
  },
  async (args) => {
    const res = await daemonFetch('/_nexus/api/accounts/capture', {
      method: 'POST',
      body: args,
    });
    const state = await collectFullState();
    return {
      isError: !res.ok,
      content: [{
        type: 'text',
        text: res.ok
          ? `已保存账号快照「${res.data?.profile?.name || args.name}」`
          : `保存失败: ${res.data?.error || res.status}`,
      }],
      structuredContent: { ok: res.ok, result: res.data, state },
    };
  }
);

// 5. Switch Account (model + app)
server.registerTool(
  'nexus_switch_account',
  {
    title: '切换 AGY 账号',
    description: '保存当前账号最新凭据并切换到目标账号快照，自动经 CodexProxyGuard 代理重启 Antigravity。',
    inputSchema: {
      profileId: z.string().min(1).describe('目标账号 Profile ID'),
    },
    _meta: { ui: { visibility: ['model', 'app'] } },
  },
  async ({ profileId }) => {
    const res = await daemonFetch('/_nexus/api/accounts/switch', {
      method: 'POST',
      body: { profileId },
    });
    return {
      isError: !res.ok,
      content: [{
        type: 'text',
        text: res.ok
          ? `已触发账号切换 (${profileId})，正在经代理重启 Antigravity。`
          : `切换失败: ${res.data?.error || res.status}`,
      }],
      structuredContent: { ok: res.ok, result: res.data },
    };
  }
);

// 6. Update Account Meta (app-only)
server.registerTool(
  'nexus_update_account',
  {
    title: 'Update Account Meta',
    description: 'Update name, email, or note of a saved account profile.',
    inputSchema: {
      id: z.string().min(1),
      name: z.string().min(1),
      email: z.string().optional(),
      note: z.string().optional(),
    },
    _meta: { ui: { visibility: ['app'] } },
  },
  async ({ id, name, email, note }) => {
    const res = await daemonFetch(`/_nexus/api/accounts/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: { name, email: email || '', note: note || '' },
    });
    const state = await collectFullState();
    return {
      isError: !res.ok,
      content: [{ type: 'text', text: res.ok ? 'updated' : (res.data?.error || 'failed') }],
      structuredContent: { ok: res.ok, result: res.data, state },
    };
  }
);

// 7. Delete Account (app-only)
server.registerTool(
  'nexus_delete_account',
  {
    title: 'Delete Account Profile',
    description: 'Delete a saved account profile from local daemon.',
    inputSchema: {
      id: z.string().min(1),
    },
    _meta: { ui: { visibility: ['app'] } },
  },
  async ({ id }) => {
    const res = await daemonFetch(`/_nexus/api/accounts/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
    const state = await collectFullState();
    return {
      isError: !res.ok,
      content: [{ type: 'text', text: res.ok ? 'deleted' : (res.data?.error || 'failed') }],
      structuredContent: { ok: res.ok, result: res.data, state },
    };
  }
);

// 8. Restart AGY via Proxy (app-only)
server.registerTool(
  'nexus_restart_agy',
  {
    title: 'Restart Antigravity',
    description: 'Restart Antigravity via configured proxy guard.',
    inputSchema: {},
    _meta: { ui: { visibility: ['app'] } },
  },
  async () => {
    const res = await daemonFetch('/_nexus/api/agy/restart', { method: 'POST' });
    return {
      isError: !res.ok,
      content: [{ type: 'text', text: res.ok ? 'restarting' : (res.data?.error || 'failed') }],
      structuredContent: { ok: res.ok, result: res.data },
    };
  }
);

// 9. Update Daemon Config (app-only)
server.registerTool(
  'nexus_update_config',
  {
    title: 'Update Daemon Config',
    description: 'Update relay URL, launch mode, or proxy settings.',
    inputSchema: {
      relayUrl: z.string().optional(),
      relayPublicUrl: z.string().optional(),
      tunnelSecret: z.string().optional(),
      clientToken: z.string().optional(),
      launchMode: z.enum(['codex-guard', 'direct-proxy', 'headless']).optional(),
      proxyAddr: z.string().optional(),
    },
    _meta: { ui: { visibility: ['app'] } },
  },
  async (args) => {
    const res = await daemonFetch('/_nexus/api/config', {
      method: 'POST',
      body: args,
    });
    const state = await collectFullState();
    return {
      isError: !res.ok,
      content: [{ type: 'text', text: res.ok ? 'saved' : (res.data?.error || 'failed') }],
      structuredContent: { ok: res.ok, result: res.data, state },
    };
  }
);

// 10. Get Pairing Info (app-only so secret token is never leaked to LLM)
server.registerTool(
  'nexus_get_pairing',
  {
    title: 'Get Tablet Pairing Info',
    description: 'Retrieve relay URL and client token for Android tablet pairing.',
    inputSchema: {},
    _meta: { ui: { visibility: ['app'] } },
  },
  async () => {
    const res = await daemonFetch('/_nexus/api/pairing');
    return {
      isError: !res.ok,
      content: [{ type: 'text', text: res.ok ? 'pairing-ready' : (res.data?.error || 'failed') }],
      structuredContent: { ok: res.ok, pairing: res.data },
    };
  }
);

// Start background LS reporter immediately
void reportLsToDaemon();
const heartbeat = setInterval(() => {
  void reportLsToDaemon();
}, 10000);
heartbeat.unref?.();

const transport = new StdioServerTransport();
await server.connect(transport);
