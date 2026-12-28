import { useMemo, useState } from 'react';
import { Check, Copy, Download, FileCode2, Globe, LayoutDashboard, RotateCcw } from 'lucide-react';

import goModRaw from '../tnl/go.mod?raw';
import makefileRaw from '../tnl/Makefile?raw';
import gitignoreRaw from '../tnl/.gitignore?raw';
import mainGoRaw from '../tnl/cmd/tnl/main.go?raw';
import serverGoRaw from '../tnl/internal/api/server.go?raw';
import cfClientRaw from '../tnl/internal/cloudflare/client.go?raw';
import cfdManagerRaw from '../tnl/internal/cloudflared/manager.go?raw';
import storeGoRaw from '../tnl/internal/config/store.go?raw';
import healthGoRaw from '../tnl/internal/health/checker.go?raw';
import qrGoRaw from '../tnl/internal/qr/qr.go?raw';
import updateGoRaw from '../tnl/internal/selfupdate/update.go?raw';
import serviceGoRaw from '../tnl/internal/tunnel/service.go?raw';
import embedGoRaw from '../tnl/web/embed.go?raw';
import webIndexRaw from '../tnl/web/index.html?raw';
import serviceUnitRaw from '../tnl/systemd/tnl.service?raw';
import installShRaw from '../tnl/install.sh?raw';
import releaseYmlRaw from '../tnl/.github/workflows/release.yml?raw';
import readmeRaw from '../tnl/README.md?raw';
import docsIndexRaw from '../tnl/docs/index.html?raw';

interface RepoFile {
  path: string;
  lang: string;
  content: string;
}

const REPO_FILES: RepoFile[] = [
  { path: 'cmd/tnl/main.go', lang: 'go', content: mainGoRaw },
  { path: 'internal/api/server.go', lang: 'go', content: serverGoRaw },
  { path: 'internal/tunnel/service.go', lang: 'go', content: serviceGoRaw },
  { path: 'internal/cloudflare/client.go', lang: 'go', content: cfClientRaw },
  { path: 'internal/cloudflared/manager.go', lang: 'go', content: cfdManagerRaw },
  { path: 'internal/config/store.go', lang: 'go', content: storeGoRaw },
  { path: 'internal/health/checker.go', lang: 'go', content: healthGoRaw },
  { path: 'internal/qr/qr.go', lang: 'go', content: qrGoRaw },
  { path: 'internal/selfupdate/update.go', lang: 'go', content: updateGoRaw },
  { path: 'web/embed.go', lang: 'go', content: embedGoRaw },
  { path: 'web/index.html', lang: 'html', content: webIndexRaw },
  { path: 'systemd/tnl.service', lang: 'ini', content: serviceUnitRaw },
  { path: 'install.sh', lang: 'bash', content: installShRaw },
  { path: '.github/workflows/release.yml', lang: 'yaml', content: releaseYmlRaw },
  { path: 'docs/index.html', lang: 'html', content: docsIndexRaw },
  { path: 'README.md', lang: 'markdown', content: readmeRaw },
  { path: 'go.mod', lang: 'gomod', content: goModRaw },
  { path: 'Makefile', lang: 'makefile', content: makefileRaw },
  { path: '.gitignore', lang: 'text', content: gitignoreRaw },
];

type TabMode = 'dashboard' | 'docs' | 'files';

function buildSandboxHtml(rawHtml: string, preconfigured: boolean): string {
  const shim = `<script>
    (() => {
      const configuredInit = ${preconfigured ? 'true' : 'false'};
      const db = {
        configured: configuredInit,
        base_domain: configuredInit ? 'home.arpa' : '',
        account_id: 'acc_9f21c8a',
        account_name: 'Personal Lab',
        zone_id: 'zn_4a8b12c',
        tunnel_id: '7d14a9b2-3e84-4a9c-9b1f-12c4e56a7890',
        tunnel_name: 'tnl-arch',
        cloudflared: {
          state: configuredInit ? 'connected' : 'stopped',
          pid: configuredInit ? 4182 : 0,
          binary_path: '/home/user/.local/share/tnl/cloudflared',
          version: '2026.2.0',
          restart_count: 0
        },
        routes: configuredInit ? [
          {
            sub: 'tv',
            fqdn: 'tv.home.arpa',
            url: 'https://tv.home.arpa',
            target: 'http://10.3.3.3:8089',
            ttl_minutes: 0,
            created_at: new Date().toISOString(),
            remaining_seconds: 0,
            target_status: 'up',
            latency_ms: 4
          },
          {
            sub: 'preview',
            fqdn: 'preview.home.arpa',
            url: 'https://preview.home.arpa',
            target: 'http://127.0.0.1:3000',
            ttl_minutes: 120,
            created_at: new Date().toISOString(),
            expires_at: new Date(Date.now() + 5400 * 1000).toISOString(),
            remaining_seconds: 5400,
            target_status: 'up',
            latency_ms: 2
          }
        ] : []
      };

      const jsonRes = (data, status = 200) =>
        new Response(JSON.stringify(data), {
          status,
          headers: { 'Content-Type': 'application/json' }
        });

      const origFetch = window.fetch.bind(window);
      window.fetch = async (input, init = {}) => {
        const url = typeof input === 'string' ? input : input.url;
        if (!url.startsWith('/api/')) return origFetch(input, init);
        const method = (init.method || 'GET').toUpperCase();
        const body = init.body ? JSON.parse(init.body) : {};
        await new Promise((r) => setTimeout(r, 260));

        if (url === '/api/status') {
          return jsonRes({
            configured: db.configured,
            base_domain: db.base_domain,
            account_id: db.account_id,
            account_name: db.account_name,
            zone_id: db.zone_id,
            tunnel_id: db.tunnel_id,
            tunnel_name: db.tunnel_name,
            routes_count: db.routes.length,
            cloudflared: db.cloudflared,
            version: 'v1.0.0'
          });
        }
        if (url === '/api/setup/verify' && method === 'POST') {
          if (!body.api_token || body.api_token.length < 4) {
            return jsonRes({ error: 'Enter any sample token (4+ chars) to test the setup wizard.' }, 400);
          }
          return jsonRes({
            valid: true,
            accounts: [{ id: 'acc_9f21c8a', name: 'Personal Lab' }],
            zones: [
              { id: 'zn_4a8b12c', name: 'home.arpa', status: 'active' },
              { id: 'zn_8c22f10', name: 'alyoxx.dev', status: 'active' }
            ],
            tunnels: [
              { id: '7d14a9b2-3e84-4a9c-9b1f-12c4e56a7890', name: 'tnl-arch', status: 'healthy' }
            ]
          });
        }
        if (url === '/api/setup/tunnels' && method === 'POST') {
          return jsonRes({
            tunnels: [{ id: '7d14a9b2-3e84-4a9c-9b1f-12c4e56a7890', name: 'tnl-arch', status: 'healthy' }]
          });
        }
        if (url === '/api/setup/complete' && method === 'POST') {
          db.configured = true;
          db.base_domain = body.base_domain || 'home.arpa';
          db.tunnel_id = body.tunnel_id || '7d14a9b2-3e84-4a9c-9b1f-12c4e56a7890';
          db.tunnel_name = body.tunnel_name || 'tnl-arch';
          db.cloudflared = {
            state: 'downloading',
            pid: 0,
            binary_path: '/home/user/.local/share/tnl/cloudflared',
            version: '2026.2.0',
            restart_count: 0
          };
          setTimeout(() => { db.cloudflared.state = 'connected'; db.cloudflared.pid = 4182; }, 1200);
          return jsonRes({
            configured: true,
            base_domain: db.base_domain,
            tunnel_id: db.tunnel_id,
            cloudflared: db.cloudflared,
            version: 'v1.0.0'
          });
        }
        if (url === '/api/setup/reset' && method === 'POST') {
          db.configured = false;
          db.routes = [];
          db.cloudflared.state = 'stopped';
          db.cloudflared.pid = 0;
          return jsonRes({ configured: false, cloudflared: db.cloudflared });
        }
        if (url === '/api/routes' && method === 'GET') {
          return jsonRes({ routes: db.routes });
        }
        if (url === '/api/routes' && method === 'POST') {
          const sub = String(body.sub || '').trim().toLowerCase();
          if (!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(sub)) {
            return jsonRes({ error: 'invalid subdomain: use lowercase letters, numbers, and hyphens only' }, 400);
          }
          let target = String(body.target || '').trim();
          if (/^\\d+$/.test(target)) target = 'http://127.0.0.1:' + target;
          else if (!target.includes('://')) target = 'http://' + target;
          const ttl = Number(body.ttl_minutes) || 0;
          const fqdn = sub + '.' + db.base_domain;
          const route = {
            sub,
            fqdn,
            url: 'https://' + fqdn,
            target,
            ttl_minutes: ttl,
            created_at: new Date().toISOString(),
            expires_at: ttl > 0 ? new Date(Date.now() + ttl * 60000).toISOString() : undefined,
            remaining_seconds: ttl * 60,
            target_status: 'up',
            latency_ms: 3
          };
          db.routes = [route, ...db.routes.filter((r) => r.sub !== sub)];
          return jsonRes(route, 201);
        }
        if (url.startsWith('/api/routes/') && method === 'DELETE') {
          const sub = decodeURIComponent(url.replace('/api/routes/', ''));
          db.routes = db.routes.filter((r) => r.sub !== sub);
          return jsonRes({ deleted: sub });
        }
        if (url === '/api/kill' && method === 'POST') {
          const n = db.routes.length;
          db.routes = [];
          return jsonRes({ killed: n });
        }
        if (url === '/api/cloudflared/restart' && method === 'POST') {
          db.cloudflared.state = 'starting';
          setTimeout(() => { db.cloudflared.state = 'connected'; }, 900);
          return jsonRes({ configured: db.configured, base_domain: db.base_domain, tunnel_id: db.tunnel_id, cloudflared: db.cloudflared });
        }
        return jsonRes({ error: 'Not found' }, 404);
      };
    })();
  </script>`;
  return rawHtml.replace('</head>', `${shim}</head>`);
}

export default function App() {
  const [tab, setTab] = useState<TabMode>('dashboard');
  const [sandboxConfigured, setSandboxConfigured] = useState(false);
  const [sandboxKey, setSandboxKey] = useState(0);
  const [selectedPath, setSelectedPath] = useState(REPO_FILES[0].path);
  const [copiedPath, setCopiedPath] = useState<string | null>(null);

  const selectedFile = useMemo(
    () => REPO_FILES.find((f) => f.path === selectedPath) ?? REPO_FILES[0],
    [selectedPath]
  );

  const sandboxHtml = useMemo(
    () => buildSandboxHtml(webIndexRaw, sandboxConfigured),
    [sandboxConfigured]
  );

  const handleCopyFile = async (file: RepoFile) => {
    try {
      await navigator.clipboard.writeText(file.content);
      setCopiedPath(file.path);
      setTimeout(() => setCopiedPath(null), 1600);
    } catch {
      // ignore clipboard errors
    }
  };

  const handleDownloadFile = (file: RepoFile) => {
    const blob = new Blob([file.content], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = file.path.split('/').pop() || 'file.txt';
    a.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="min-h-screen bg-[#09090b] text-zinc-100 flex flex-col">
      {/* 3-Zone Top Bar */}
      <header className="border-b border-white/10 bg-zinc-950/80 backdrop-blur-xl px-6 py-3.5 flex items-center justify-between gap-8">
        <span className="text-lg font-bold tracking-tight text-white whitespace-nowrap shrink-0">
          tnl
        </span>

        <nav className="flex items-center gap-6 text-sm font-medium">
          <button
            type="button"
            onClick={() => setTab('dashboard')}
            className={`inline-flex items-center gap-2 whitespace-nowrap shrink-0 transition-colors cursor-pointer ${
              tab === 'dashboard' ? 'text-white' : 'text-zinc-400 hover:text-zinc-200'
            }`}
          >
            <LayoutDashboard className="w-4 h-4" />
            <span>Embedded Web UI</span>
          </button>
          <button
            type="button"
            onClick={() => setTab('docs')}
            className={`inline-flex items-center gap-2 whitespace-nowrap shrink-0 transition-colors cursor-pointer ${
              tab === 'docs' ? 'text-white' : 'text-zinc-400 hover:text-zinc-200'
            }`}
          >
            <Globe className="w-4 h-4" />
            <span>GitHub Pages</span>
          </button>
          <button
            type="button"
            onClick={() => setTab('files')}
            className={`inline-flex items-center gap-2 whitespace-nowrap shrink-0 transition-colors cursor-pointer ${
              tab === 'files' ? 'text-white' : 'text-zinc-400 hover:text-zinc-200'
            }`}
          >
            <FileCode2 className="w-4 h-4" />
            <span>Go Source ({REPO_FILES.length})</span>
          </button>
        </nav>

        <div className="flex items-center gap-2 shrink-0">
          {tab === 'dashboard' ? (
            <button
              type="button"
              onClick={() => {
                setSandboxConfigured((prev) => !prev);
                setSandboxKey((k) => k + 1);
              }}
              className="inline-flex items-center gap-2 px-3.5 py-2 rounded-lg text-xs font-medium bg-blue-600 hover:bg-blue-500 text-white transition-colors whitespace-nowrap shrink-0 cursor-pointer"
            >
              <RotateCcw className="w-3.5 h-3.5" />
              <span>{sandboxConfigured ? 'View Setup Wizard' : 'Skip to Dashboard'}</span>
            </button>
          ) : (
            <button
              type="button"
              onClick={() => handleDownloadFile(selectedFile)}
              className="inline-flex items-center gap-2 px-3.5 py-2 rounded-lg text-xs font-medium bg-zinc-800 hover:bg-zinc-700 text-zinc-100 border border-white/10 transition-colors whitespace-nowrap shrink-0 cursor-pointer"
            >
              <Download className="w-3.5 h-3.5" />
              <span>Download File</span>
            </button>
          )}
        </div>
      </header>

      {/* Main Viewport */}
      {tab === 'dashboard' && (
        <main className="flex-1 flex flex-col">
          <iframe
            key={`${sandboxConfigured}-${sandboxKey}`}
            title="tnl Embedded Web Dashboard Preview"
            srcDoc={sandboxHtml}
            className="w-full flex-1 border-0 min-h-[calc(100vh-58px)]"
          />
        </main>
      )}

      {tab === 'docs' && (
        <main className="flex-1 flex flex-col">
          <iframe
            title="tnl GitHub Pages Preview"
            srcDoc={docsIndexRaw}
            className="w-full flex-1 border-0 min-h-[calc(100vh-58px)]"
          />
        </main>
      )}

      {tab === 'files' && (
        <main className="flex-1 grid grid-cols-1 lg:grid-cols-[290px_minmax(0,1fr)] min-h-[calc(100vh-58px)]">
          <aside className="border-r border-white/10 bg-zinc-950/60 p-4 overflow-y-auto">
            <div className="text-xs font-medium text-zinc-400 px-2.5 pb-3">
              tnl Repository Tree
            </div>
            <div className="space-y-1">
              {REPO_FILES.map((file) => {
                const active = file.path === selectedFile.path;
                return (
                  <button
                    key={file.path}
                    type="button"
                    onClick={() => setSelectedPath(file.path)}
                    className={`w-full text-left px-3 py-2 rounded-lg text-xs font-mono truncate transition-colors cursor-pointer ${
                      active
                        ? 'bg-blue-600/20 text-blue-300 border border-blue-500/30'
                        : 'text-zinc-400 hover:text-zinc-200 hover:bg-white/5 border border-transparent'
                    }`}
                  >
                    {file.path}
                  </button>
                );
              })}
            </div>
          </aside>

          <section className="flex flex-col min-w-0 bg-[#0c0c0f]">
            <div className="flex items-center justify-between gap-4 px-5 py-3 border-b border-white/10 bg-zinc-950/40">
              <span className="font-mono text-xs text-zinc-300 truncate">{selectedFile.path}</span>
              <div className="flex items-center gap-2 shrink-0">
                <button
                  type="button"
                  onClick={() => handleCopyFile(selectedFile)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-xs font-medium bg-zinc-800 hover:bg-zinc-700 text-zinc-200 border border-white/10 transition-colors cursor-pointer"
                >
                  {copiedPath === selectedFile.path ? (
                    <>
                      <Check className="w-3.5 h-3.5 text-emerald-400" />
                      <span>Copied</span>
                    </>
                  ) : (
                    <>
                      <Copy className="w-3.5 h-3.5" />
                      <span>Copy</span>
                    </>
                  )}
                </button>
                <button
                  type="button"
                  onClick={() => handleDownloadFile(selectedFile)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-xs font-medium bg-zinc-800 hover:bg-zinc-700 text-zinc-200 border border-white/10 transition-colors cursor-pointer"
                >
                  <Download className="w-3.5 h-3.5" />
                  <span>Save</span>
                </button>
              </div>
            </div>
            <pre className="flex-1 p-5 overflow-auto text-xs leading-6 text-zinc-300 font-mono">
              <code>{selectedFile.content}</code>
            </pre>
          </section>
        </main>
      )}
    </div>
  );
}
