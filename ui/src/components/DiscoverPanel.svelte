<script lang="ts">
  import { hubPopular, hubSearch, hubRepoFiles, hubDownload, hubHardware, hubCancelDownload, hubClearDownloads, downloads, HubDisabledError } from "../stores/api";
  import RepoDetailDialog from "./RepoDetailDialog.svelte";
  import GgufGuideDialog from "./GgufGuideDialog.svelte";
  import SuggestBadge from "./SuggestBadge.svelte";
  import { rateModelFit, typeHint, supportsToolCalling, type Hardware } from "../lib/modelFit";
  import type { HubRepo, HubFile } from "../lib/types";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import Tag from "./Tag.svelte";
  import { Info } from "@lucide/svelte";

  let query = $state("");
  let repos = $state<HubRepo[]>([]);
  let loading = $state(false);
  let disabledMessage = $state("");
  let errorMessage = $state("");

  let expandedRepo = $state<string | null>(null);
  let repoFiles = $state<HubFile[]>([]);
  let filesLoading = $state(false);
  let detailRepo = $state<string | null>(null);
  let hardware = $state<Hardware | null>(null);
  let guideOpen = $state(false);

  type SortKey = "downloads" | "likes" | "lastModified" | "id";
  let sortKey = $state<SortKey>("downloads");

  let sortedRepos = $derived.by(() => {
    const arr = [...repos];
    arr.sort((a, b) => {
      switch (sortKey) {
        case "id":
          return a.id.localeCompare(b.id);
        case "lastModified":
          return (b.lastModified || "").localeCompare(a.lastModified || "");
        default:
          return b[sortKey] - a[sortKey];
      }
    });
    return arr;
  });

  // files already being downloaded (keyed by repo/file)
  let activeFiles = $derived(new Set($downloads.filter((d) => d.state === "downloading").map((d) => `${d.repo}/${d.file}`)));
  let completedFiles = $derived(new Set($downloads.filter((d) => d.state === "completed").map((d) => `${d.repo}/${d.file}`)));

  let activeDownloads = $derived($downloads.filter((d) => d.state !== "completed"));
  let hasFinishedDownloads = $derived(activeDownloads.some((d) => d.state !== "downloading"));

  async function loadRepos(): Promise<void> {
    loading = true;
    errorMessage = "";
    try {
      repos = query.trim() ? await hubSearch(query.trim()) : await hubPopular();
    } catch (e) {
      if (e instanceof HubDisabledError) {
        disabledMessage = e.message;
      } else {
        errorMessage = e instanceof Error ? e.message : String(e);
      }
    } finally {
      loading = false;
    }
  }

  async function toggleRepo(repoId: string): Promise<void> {
    if (expandedRepo === repoId) {
      expandedRepo = null;
      return;
    }
    expandedRepo = repoId;
    repoFiles = [];
    filesLoading = true;
    errorMessage = "";
    try {
      repoFiles = await hubRepoFiles(repoId);
    } catch (e) {
      errorMessage = e instanceof Error ? e.message : String(e);
    } finally {
      filesLoading = false;
    }
  }

  async function startDownload(repoId: string, file: HubFile): Promise<void> {
    errorMessage = "";
    try {
      await hubDownload(repoId, file.name);
    } catch (e) {
      errorMessage = e instanceof Error ? e.message : String(e);
    }
  }

  async function handleClearDownloads(): Promise<void> {
    await hubClearDownloads();
  }

  function formatBytes(n: number): string {
    if (n >= 1024 ** 3) return `${(n / 1024 ** 3).toFixed(1)} GB`;
    if (n >= 1024 ** 2) return `${(n / 1024 ** 2).toFixed(1)} MB`;
    return `${(n / 1024).toFixed(0)} KB`;
  }

  function progressPct(d: { downloadedBytes: number; totalBytes: number }): number {
    return d.totalBytes > 0 ? Math.min(100, (d.downloadedBytes / d.totalBytes) * 100) : 0;
  }

  function formatCount(n: number): string {
    if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
    if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
    return `${n}`;
  }

  function timeAgo(iso: string): string {
    if (!iso) return "";
    const then = new Date(iso).getTime();
    if (isNaN(then)) return "";
    const days = Math.floor((Date.now() - then) / 86_400_000);
    if (days < 1) return "today";
    if (days < 31) return `${days} day${days === 1 ? "" : "s"} ago`;
    if (days < 365) {
      const months = Math.floor(days / 30);
      return `${months} month${months === 1 ? "" : "s"} ago`;
    }
    const years = Math.floor(days / 365);
    return `${years} year${years === 1 ? "" : "s"} ago`;
  }

  $effect(() => {
    void loadRepos();
    hubHardware()
      .then((hw) => (hardware = hw))
      .catch(() => (hardware = null)); // no badges when unavailable
  });
</script>

<div class="flex h-full flex-col">
  <div class="shrink-0">
    <div class="flex items-baseline gap-3">
      <h2 class="pb-0">Discover</h2>
      <Button variant="ghost" size="sm" class="text-xs" onclick={() => (guideOpen = true)} title="How to read GGUF model names">
        <Info class="size-3.5" />
        Model names explained
      </Button>
    </div>
    {#if disabledMessage}
      <p class="text-muted-foreground mt-2">
        Hub downloads are disabled. Set <code>modelsDir</code> in your configuration file to enable downloading
        models from HuggingFace.
      </p>
    {:else}
      <form
        class="flex gap-2 mt-2"
        onsubmit={(e) => {
          e.preventDefault();
          void loadRepos();
        }}
      >
        <Input
          type="text"
          class="flex-1"
          placeholder="Search GGUF models on HuggingFace..."
          bind:value={query}
        />
        <Button type="submit" disabled={loading}>{loading ? "Searching..." : "Search"}</Button>
      </form>
      <div class="flex justify-end items-center gap-2 mt-2 text-sm text-muted-foreground">
        <label for="hub-sort">Sort:</label>
        <select id="hub-sort" class="bg-background border-input rounded-md px-2 py-1" bind:value={sortKey}>
          <option value="downloads">Most downloads</option>
          <option value="likes">Most likes</option>
          <option value="lastModified">Recently updated</option>
          <option value="id">Name (A-Z)</option>
        </select>
      </div>
    {/if}
    {#if errorMessage}
      <p class="text-destructive mt-2">{errorMessage}</p>
    {/if}
  </div>

  {#if !disabledMessage}
    {#if activeDownloads.length > 0}
      <div class="shrink-0 mt-2 rounded-lg border p-3">
        <div class="flex justify-between items-center mb-2">
          <h3 class="pb-0 text-sm font-semibold">Downloads</h3>
          {#if hasFinishedDownloads}
            <Button variant="outline" size="sm" onclick={() => void handleClearDownloads()}>Clear</Button>
          {/if}
        </div>
        <div class="space-y-2">
          {#each activeDownloads as d (d.id)}
            <div class="rounded-md border p-2">
              <div class="flex justify-between items-center gap-2">
                <span class="min-w-0 flex-1 truncate text-sm font-medium" title="{d.repo}/{d.file}">{d.file}</span>
                {#if d.state === "downloading"}
                  <Button variant="outline" size="sm" onclick={() => hubCancelDownload(d.id)}>Cancel</Button>
                {/if}
              </div>
              {#if d.state === "downloading"}
                <div class="bg-muted rounded h-2 mt-1" role="progressbar" aria-valuenow={Math.round(progressPct(d))} aria-valuemin={0} aria-valuemax={100}>
                  <div class="bg-primary h-2 rounded" style="width: {progressPct(d)}%"></div>
                </div>
                <p class="text-xs text-muted-foreground mt-1">
                  {formatBytes(d.downloadedBytes)} / {formatBytes(d.totalBytes)} : {formatBytes(d.speedBps)}/s
                </p>
              {:else if d.state === "error"}
                <p class="text-xs text-destructive mt-1">{d.error}</p>
              {:else}
                <p class="text-xs text-muted-foreground mt-1">{d.state}</p>
              {/if}
            </div>
          {/each}
        </div>
      </div>
    {/if}
    <div class="flex-1 overflow-y-auto mt-2 space-y-2">
      {#each sortedRepos as repo (repo.id)}
        <div class="rounded-lg border hover:bg-muted/50">
          <button class="w-full text-left px-4 py-3 cursor-pointer" onclick={() => void toggleRepo(repo.id)}>
            <div class="flex justify-between items-start gap-2">
              <span class="font-semibold break-all text-base">{repo.id}</span>
              <span
                class="shrink-0 text-muted-foreground hover:text-foreground"
                title="Model details"
                role="button"
                tabindex="0"
                onclick={(e) => {
                  e.stopPropagation();
                  detailRepo = repo.id;
                }}
                onkeydown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.stopPropagation();
                    detailRepo = repo.id;
                  }
                }}
              >
                <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" class="w-5 h-5">
                  <path fill-rule="evenodd" d="M2.25 12c0-5.385 4.365-9.75 9.75-9.75s9.75 4.365 9.75 9.75-4.365 9.75-9.75 9.75S2.25 17.385 2.25 12Zm8.706-1.442c1.146-.573 2.437.463 2.126 1.706l-.709 2.836.042-.02a.75.75 0 0 1 .67 1.34l-.04.022c-1.147.573-2.438-.463-2.127-1.706l.71-2.836-.042.02a.75.75 0 1 1-.671-1.34l.041-.022ZM12 9a.75.75 0 1 0 0-1.5.75.75 0 0 0 0 1.5Z" clip-rule="evenodd" />
                </svg>
              </span>
            </div>
            <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground mt-1">
              {#if repo.pipelineTag}
                <Tag class="px-1.5 border">{repo.pipelineTag}</Tag>
              {/if}
              {#if typeHint(repo.pipelineTag)}
                <Tag class="px-1.5 border border-amber-500/50 text-amber-700 dark:text-amber-400">
                  {typeHint(repo.pipelineTag)}
                </Tag>
              {/if}
              {#if supportsToolCalling(repo.tags)}
                <span
                  class="rounded-md border border-teal-500/50 bg-teal-500/15 px-1.5 py-0.5 text-xs font-medium text-teal-700 dark:text-teal-300"
                  title="Tagged by the uploader as supporting tool/function calling. Not verified by llama-swap, so check the model card."
                >
                  tool calling
                </span>
              {/if}
              {#if repo.lastModified}
                <span>Updated {timeAgo(repo.lastModified)}</span>
              {/if}
              <span class="flex items-center gap-1" title="{repo.downloads.toLocaleString()} downloads">
                <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" class="w-3.5 h-3.5">
                  <path fill-rule="evenodd" d="M12 2.25a.75.75 0 0 1 .75.75v11.69l3.22-3.22a.75.75 0 1 1 1.06 1.06l-4.5 4.5a.75.75 0 0 1-1.06 0l-4.5-4.5a.75.75 0 1 1 1.06-1.06l3.22 3.22V3a.75.75 0 0 1 .75-.75Zm-9 13.5a.75.75 0 0 1 .75.75v2.25a1.5 1.5 0 0 0 1.5 1.5h13.5a1.5 1.5 0 0 0 1.5-1.5V16.5a.75.75 0 0 1 1.5 0v2.25a3 3 0 0 1-3 3H5.25a3 3 0 0 1-3-3V16.5a.75.75 0 0 1 .75-.75Z" clip-rule="evenodd" />
                </svg>
                {formatCount(repo.downloads)}
              </span>
              <span class="flex items-center gap-1" title="{repo.likes.toLocaleString()} likes">
                <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" class="w-3.5 h-3.5">
                  <path d="m11.645 20.91-.007-.003-.022-.012a15.247 15.247 0 0 1-.383-.218 25.18 25.18 0 0 1-4.244-3.17C4.688 15.36 2.25 12.174 2.25 8.25 2.25 5.322 4.714 3 7.688 3A5.5 5.5 0 0 1 12 5.052 5.5 5.5 0 0 1 16.313 3c2.973 0 5.437 2.322 5.437 5.25 0 3.925-2.438 7.111-4.739 9.256a25.175 25.175 0 0 1-4.244 3.17 15.247 15.247 0 0 1-.383.219l-.022.012-.007.004-.003.001a.752.752 0 0 1-.704 0l-.003-.001Z" />
                </svg>
                {formatCount(repo.likes)}
              </span>
            </div>
          </button>

          {#if expandedRepo === repo.id}
            <div class="px-4 pb-3 border-t">
              {#if filesLoading}
                <p class="text-muted-foreground pt-2">Loading files...</p>
              {:else if repoFiles.length === 0}
                <p class="text-muted-foreground pt-2">No GGUF files found in this repo.</p>
              {:else}
                <table class="w-full mt-2 text-base">
                  <tbody>
                    {#each repoFiles as file (file.name)}
                      {@const fit = rateModelFit(file.size, hardware)}
                      <tr class="rounded transition-colors hover:bg-muted">
                        <td class="break-all">{file.name}</td>
                        <td class="w-20">{file.quant}</td>
                        <td class="w-24 text-right">{formatBytes(file.size)}</td>
                        <td class="w-56 text-right whitespace-nowrap py-1">
                          {#if fit.level !== "unknown"}
                            <span class="relative group inline-block mr-2">
                              <span
                                class="text-xs font-semibold px-1.5 py-0.5 rounded cursor-help text-white
                                  {fit.level === 'great' ? 'bg-green-600' : ''}
                                  {fit.level === 'good' ? 'bg-teal-600' : ''}
                                  {fit.level === 'tight' ? 'bg-amber-600' : ''}
                                  {fit.level === 'too-large' ? 'bg-red-600' : ''}">{fit.label}</span>
                              <span
                                class="absolute bottom-full right-0 mb-2 w-72 px-3 py-2 bg-gray-900 text-white text-xs rounded-md
                                  opacity-0 group-hover:opacity-100 transition-opacity duration-200 pointer-events-none
                                  whitespace-normal text-left z-50 block"
                              >
                                {fit.reason}
                              </span>
                            </span>
                            <SuggestBadge repo={repo.id} file={file} pipelineTag={repo.pipelineTag} />
                          {/if}
                          {#if file.downloaded || completedFiles.has(`${repo.id}/${file.name}`)}
                            <Tag class="bg-success/15 text-success">Downloaded</Tag>
                          {:else if activeFiles.has(`${repo.id}/${file.name}`)}
                            <Tag class="bg-warning/15 text-warning">downloading</Tag>
                          {:else}
                            <Button variant="outline" size="sm" onclick={() => void startDownload(repo.id, file)}>Download</Button>
                          {/if}
                        </td>
                      </tr>
                    {/each}
                  </tbody>
                </table>
              {/if}
            </div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</div>

<RepoDetailDialog repo={detailRepo} onclose={() => (detailRepo = null)} />
<GgufGuideDialog open={guideOpen} onclose={() => (guideOpen = false)} />
