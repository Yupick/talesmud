<script>
  import { onMount } from "svelte";
  import { getAuth } from "../auth.js";
  import { backend } from "../api/base.js";
  import { getLiveInstances, getServerInfo } from "../api/live.js";
  import { getGuestStatsSummary } from "../api/gueststats.js";

  const { isAuthenticated, authToken } = getAuth();

  let loading = false;
  let error = "";
  let info = null;
  let guestSummary = null;
  let instances = [];
  let health = null;
  let lastLoaded = null;

  async function load() {
    if (!$authToken) return;
    loading = true;
    error = "";
    const headers = { Authorization: `Bearer ${$authToken}` };
    try {
      const [serverInfo, summary, inst, healthRes] = await Promise.all([
        getServerInfo().catch(() => null),
        new Promise((resolve) => getGuestStatsSummary($authToken, resolve, () => resolve(null))),
        getLiveInstances($authToken).catch(() => []),
        fetch(`${window.location.origin}/health`).then((r) => (r.ok ? r.json() : null)).catch(() => null),
      ]);
      info = serverInfo;
      guestSummary = summary;
      instances = Array.isArray(inst) ? inst : [];
      health = healthRes;
      lastLoaded = new Date();
    } catch (err) {
      error = err?.message || "Failed to load server status.";
    } finally {
      loading = false;
    }
  }

  function fmt(value) {
    if (value === null || value === undefined || value === "") return "—";
    return String(value);
  }

  $: if ($isAuthenticated && $authToken && !lastLoaded && !loading) {
    load();
  }

  onMount(() => {
    if ($isAuthenticated && $authToken) load();
  });
</script>

{#if !$isAuthenticated}
  <div class="px-6 py-12 text-center text-sm text-slate-500 dark:text-slate-400">
    Please log in to access Creator tools.
  </div>
{:else}
  <div class="flex h-full min-h-0 flex-col overflow-y-auto">
    <div class="p-8 pb-6">
      <div class="max-w-5xl mx-auto space-y-6">
        <div class="flex flex-col md:flex-row md:items-end justify-between gap-4">
          <div class="space-y-1">
            <h1 class="text-3xl font-bold tracking-tight">Server</h1>
            <p class="text-slate-500 dark:text-slate-400 text-sm">
              Admin view of the running server. Use this for alpha smoke checks and operations handoff.
            </p>
          </div>
          <div class="flex items-center gap-3">
            {#if lastLoaded}
              <span class="text-xs text-slate-400">Updated {lastLoaded.toLocaleTimeString()}</span>
            {/if}
            <button class="btn btn-primary" type="button" on:click={load} disabled={loading}>
              <span class="material-symbols-outlined text-sm">refresh</span>
              {loading ? "Refreshing..." : "Refresh"}
            </button>
          </div>
        </div>

        {#if error}
          <div class="card p-4 text-sm text-red-400">{error}</div>
        {/if}

        <div class="grid grid-cols-1 md:grid-cols-4 gap-4">
          <div class="card p-5">
            <p class="text-[10px] font-bold uppercase tracking-wider text-slate-400">Server</p>
            <p class="mt-2 text-xl font-semibold">{fmt(info?.serverName || "TalesMUD")}</p>
            <p class="text-xs text-slate-400 mt-1">{fmt(info?.host)}</p>
          </div>
          <div class="card p-5">
            <p class="text-[10px] font-bold uppercase tracking-wider text-slate-400">Environment</p>
            <p class="mt-2 text-xl font-semibold">{fmt(info?.envLabel || "default")}</p>
            <p class="text-xs text-slate-400 mt-1">Theme: {fmt(info?.defaultTheme)}</p>
          </div>
          <div class="card p-5">
            <p class="text-[10px] font-bold uppercase tracking-wider text-slate-400">Health</p>
            <p class="mt-2 text-xl font-semibold {health?.status === 'ok' ? 'text-emerald-400' : 'text-slate-200'}">
              {fmt(health?.status || "unknown")}
            </p>
            <p class="text-xs text-slate-400 mt-1">/api/health</p>
          </div>
          <div class="card p-5">
            <p class="text-[10px] font-bold uppercase tracking-wider text-slate-400">Active Guests</p>
            <p class="mt-2 text-xl font-semibold">{guestSummary?.activeNow ?? "—"}</p>
            <p class="text-xs text-slate-400 mt-1">Live guest sessions</p>
          </div>
        </div>

        <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
          <div class="card p-6">
            <h2 class="text-lg font-semibold mb-4">Server Info</h2>
            <dl class="space-y-3 text-sm">
              <div class="flex justify-between gap-4"><dt class="text-slate-400">Name</dt><dd class="font-mono text-xs">{fmt(info?.serverName)}</dd></div>
              <div class="flex justify-between gap-4"><dt class="text-slate-400">Host</dt><dd class="font-mono text-xs break-all">{fmt(info?.host)}</dd></div>
              <div class="flex justify-between gap-4"><dt class="text-slate-400">Env label</dt><dd class="font-mono text-xs">{fmt(info?.envLabel)}</dd></div>
              <div class="flex justify-between gap-4"><dt class="text-slate-400">Default theme</dt><dd class="font-mono text-xs">{fmt(info?.defaultTheme)}</dd></div>
            </dl>
            <p class="text-xs text-slate-500 mt-4">
              Public info comes from <code>/api/server-info</code>. Operational controls (start/stop/restart, logs, backup/restore) are not exposed by the server API yet.
            </p>
          </div>

          <div class="card p-6">
            <h2 class="text-lg font-semibold mb-4">Runtime Snapshot</h2>
            <dl class="space-y-3 text-sm">
              <div class="flex justify-between gap-4"><dt class="text-slate-400">Active guest sessions</dt><dd>{guestSummary?.activeNow ?? "—"}</dd></div>
              <div class="flex justify-between gap-4"><dt class="text-slate-400">Guest sessions today</dt><dd>{guestSummary?.today ?? "—"}</dd></div>
              <div class="flex justify-between gap-4"><dt class="text-slate-400">Live dungeon instances</dt><dd>{instances.length}</dd></div>
              <div class="flex justify-between gap-4"><dt class="text-slate-400">Health endpoint</dt><dd class="font-mono text-xs">{fmt(health?.status || "no response")}</dd></div>
            </dl>
            <p class="text-xs text-slate-500 mt-4">
              For player/NPC operations use <strong>Players</strong>. For content safety use <strong>Health</strong>/<strong>Drift</strong>. For privileged actions use <strong>Audit log</strong>.
            </p>
          </div>
        </div>

        <div class="card overflow-hidden">
          <div class="px-5 py-4 border-b border-slate-200 dark:border-slate-800">
            <h2 class="text-sm font-bold uppercase tracking-wider text-slate-400">Live Dungeon Instances</h2>
          </div>
          {#if instances.length === 0}
            <div class="p-6 text-sm text-slate-400">No active dungeon instances.</div>
          {:else}
            <div class="overflow-x-auto">
              <table class="w-full text-sm">
                <thead>
                  <tr class="border-b border-slate-200 dark:border-slate-800">
                    <th class="px-4 py-3 text-left text-[10px] font-bold uppercase tracking-wider text-slate-400">Copy ID</th>
                    <th class="px-4 py-3 text-left text-[10px] font-bold uppercase tracking-wider text-slate-400">Dungeon</th>
                    <th class="px-4 py-3 text-left text-[10px] font-bold uppercase tracking-wider text-slate-400">Owner</th>
                    <th class="px-4 py-3 text-right text-[10px] font-bold uppercase tracking-wider text-slate-400">Players</th>
                    <th class="px-4 py-3 text-left text-[10px] font-bold uppercase tracking-wider text-slate-400">Zone</th>
                  </tr>
                </thead>
                <tbody>
                  {#each instances as inst (inst.id)}
                    <tr class="border-b border-slate-100 dark:border-slate-800/50">
                      <td class="px-4 py-2.5 font-mono text-xs text-slate-400">{fmt(inst.id)}</td>
                      <td class="px-4 py-2.5">{fmt(inst.dungeonName || inst.dungeonId)}</td>
                      <td class="px-4 py-2.5 font-mono text-xs text-slate-400">{fmt(inst.ownerName || inst.ownerId)}</td>
                      <td class="px-4 py-2.5 text-right">{inst.occupants?.length || 0}</td>
                      <td class="px-4 py-2.5 font-mono text-xs text-slate-400">{fmt(inst.zoneId)}</td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {/if}
        </div>
      </div>
    </div>
  </div>
{/if}
