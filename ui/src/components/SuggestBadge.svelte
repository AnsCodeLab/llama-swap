<script module lang="ts">
  import type { HubSuggestVerdict } from "../stores/api";

  type Entry =
    | { status: "loading" }
    | { status: "ok"; verdict: HubSuggestVerdict }
    | { status: "off" }
    | { status: "error"; message: string };

  // Module-level cache: one LLM call per file per session. The server also
  // caches for an hour, so revisits are cheap either way.
  const cache = new Map<string, Entry | Promise<Entry>>();
</script>

<script lang="ts">
  import { getHubSuggest } from "../stores/api";
  import type { HubFile } from "../lib/types";

  let {
    repo,
    file,
    pipelineTag,
  }: { repo: string; file: HubFile; pipelineTag?: string } = $props();

  async function load(): Promise<Entry> {
    try {
      const verdict = await getHubSuggest(repo, file, pipelineTag);
      return { status: "ok", verdict };
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      // 503 means suggestions are off, 401 means the viewer is logged out:
      // both hide the badge instead of nagging.
      if (/503|disabled|401|unauthorized/i.test(message)) return { status: "off" };
      return { status: "error", message };
    }
  }

  let entry = $state<Entry>({ status: "loading" });

  $effect(() => {
    const key = `${repo}/${file.name}`;
    const cached = cache.get(key);
    if (cached) {
      if ("then" in cached) {
        void cached.then((e) => {
          entry = e;
        });
      } else {
        entry = cached;
      }
      return;
    }
    const pending = load().then((e) => {
      cache.set(key, e);
      return e;
    });
    cache.set(key, pending);
    void pending.then((e) => {
      entry = e;
    });
  });
</script>

{#if entry.status === "ok"}
  <span class="relative group inline-block mr-2" title="AI suggestion: {entry.verdict.reason}">
    <span
      class="text-xs font-semibold px-1.5 py-0.5 rounded cursor-help text-white
        {entry.verdict.verdict === 'fit' ? 'bg-green-600' : ''}
        {entry.verdict.verdict === 'tight' ? 'bg-amber-600' : ''}
        {entry.verdict.verdict === 'too-large' ? 'bg-red-600' : ''}">AI {entry.verdict.verdict}</span>
  </span>
{:else if entry.status === "error"}
  <span class="text-xs text-muted-foreground mr-2" title="AI suggestion failed: {entry.message}">AI n/a</span>
{/if}
