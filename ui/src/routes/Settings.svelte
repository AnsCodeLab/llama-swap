<script lang="ts">
  import { onMount } from "svelte";
  import { connectionState, themeName, themeMode, themes, type ThemeMode } from "../stores/theme";
  import {
    versionInfo,
    getAuthStatus,
    setAuthCredentials,
    listApiKeys,
    generateApiKey,
    deleteApiKey,
    revealApiKey,
    getHubTokenStatus,
    setHubToken,
  } from "../stores/api";
  import type { AuthStatus, ApiKeyEntry } from "../lib/types";
  import { showCapabilityTags } from "../stores/modelDisplay";
  import { showGenerationStats } from "../stores/generationStats";
  import { incognito } from "../stores/incognito";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as Switch from "$lib/components/ui/switch/index.js";
  import * as Label from "$lib/components/ui/label/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";

  const modes: { value: ThemeMode; label: string }[] = [
    { value: "light", label: "Light" },
    { value: "dark", label: "Dark" },
    { value: "system", label: "System" },
  ];

  let themeLabel = $derived(themes.find((t) => t.value === $themeName)?.label ?? "Default");
  let modeLabel = $derived(modes.find((m) => m.value === $themeMode)?.label ?? "System");

  let authStatus = $state<AuthStatus>({ enabled: false, username: "" });
  let username = $state("");
  let password = $state("");
  let confirmPassword = $state("");
  let authError = $state("");
  let authSaving = $state(false);

  let apiKeys = $state<ApiKeyEntry[]>([]);
  let newKeyLabel = $state("");
  let generatedKey = $state("");
  let generatedKeyCopied = $state(false);
  let apiKeysError = $state("");
  let copiedRowId = $state("");

  let hubTokenConfigured = $state(false);
  let hubToken = $state("");
  let hubTokenError = $state("");
  let hubTokenSaving = $state(false);

  async function loadHubTokenStatus(): Promise<void> {
    hubTokenConfigured = (await getHubTokenStatus()).configured;
  }

  async function handleSaveHubToken(): Promise<void> {
    hubTokenError = "";
    hubTokenSaving = true;
    try {
      await setHubToken(hubToken.trim());
      hubToken = "";
      await loadHubTokenStatus();
    } catch (e) {
      hubTokenError = e instanceof Error ? e.message : String(e);
    } finally {
      hubTokenSaving = false;
    }
  }

  async function loadAuthStatus(): Promise<void> {
    authStatus = await getAuthStatus();
    username = authStatus.username;
  }

  async function loadApiKeys(): Promise<void> {
    apiKeys = await listApiKeys();
  }

  onMount(() => {
    void loadAuthStatus().catch((e) => {
      authError = e instanceof Error ? e.message : String(e);
    });
    void loadApiKeys().catch((e) => {
      apiKeysError = e instanceof Error ? e.message : String(e);
    });
    void loadHubTokenStatus().catch((e) => {
      hubTokenError = e instanceof Error ? e.message : String(e);
    });
  });

  async function handleSaveAuth(): Promise<void> {
    authError = "";
    if (password !== confirmPassword) {
      authError = "Passwords do not match";
      return;
    }
    if (username === "" && password === "") {
      if (!confirm("Anyone will be able to access this server. Continue?")) {
        return;
      }
    }
    authSaving = true;
    try {
      await setAuthCredentials(username, password);
      password = "";
      confirmPassword = "";
      await loadAuthStatus();
    } catch (e) {
      authError = e instanceof Error ? e.message : String(e);
    } finally {
      authSaving = false;
    }
  }

  async function handleGenerateKey(): Promise<void> {
    apiKeysError = "";
    try {
      const result = await generateApiKey(newKeyLabel.trim());
      generatedKey = result.key;
      generatedKeyCopied = false;
      newKeyLabel = "";
      await loadApiKeys();
    } catch (e) {
      apiKeysError = e instanceof Error ? e.message : String(e);
    }
  }

  async function handleDeleteKey(entry: ApiKeyEntry): Promise<void> {
    const label = entry.label || entry.maskedKey;
    if (!confirm(`Delete API key "${label}"? Any client using it will lose access immediately.`)) {
      return;
    }
    apiKeysError = "";
    try {
      await deleteApiKey(entry.id);
      await loadApiKeys();
    } catch (e) {
      apiKeysError = e instanceof Error ? e.message : String(e);
    }
  }

  async function copyTextToClipboard(text: string): Promise<void> {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return;
    }
    // Fallback for non-secure contexts (HTTP on a non-localhost origin),
    // where navigator.clipboard is unavailable.
    const textarea = document.createElement("textarea");
    textarea.value = text;
    textarea.style.position = "fixed";
    textarea.style.left = "-9999px";
    document.body.appendChild(textarea);
    textarea.select();
    document.execCommand("copy");
    document.body.removeChild(textarea);
  }

  async function copyGeneratedKey(): Promise<void> {
    try {
      await copyTextToClipboard(generatedKey);
      generatedKeyCopied = true;
      setTimeout(() => (generatedKeyCopied = false), 1500);
    } catch (err) {
      console.error("Failed to copy:", err);
      apiKeysError = "Could not copy to clipboard; select the key text and copy it manually.";
    }
  }

  function dismissGeneratedKey(): void {
    generatedKey = "";
  }

  // Fetches an existing key's plaintext value on demand and copies it. This
  // is a deliberate relaxation of "shown once at creation": any
  // authenticated user of this page can copy any key at any time, which
  // widens what a compromised Settings session can exfiltrate compared to
  // the creation-only exposure window used elsewhere in this feature.
  async function handleCopyExistingKey(entry: ApiKeyEntry): Promise<void> {
    apiKeysError = "";
    try {
      const key = await revealApiKey(entry.id);
      await copyTextToClipboard(key);
      copiedRowId = entry.id;
      setTimeout(() => (copiedRowId = ""), 1500);
    } catch (e) {
      apiKeysError = e instanceof Error ? e.message : String(e);
    }
  }
</script>

<div class="p-2">
  <div class="mt-4 mb-4">
    <h3 class="text-lg font-semibold">Settings</h3>
  </div>

  <div class="rounded-lg border p-4 space-y-3 max-w-md mb-4">
    <h4 class="text-sm font-semibold text-muted-foreground">Appearance</h4>
    <div class="flex items-center justify-between gap-4">
      <span class="text-sm">Theme</span>
      <Select.Root
        type="single"
        value={$themeName}
        onValueChange={(v) => v && themeName.set(v as typeof $themeName)}
      >
        <Select.Trigger class="w-40">{themeLabel}</Select.Trigger>
        <Select.Content>
          {#each themes as theme (theme.value)}
            <Select.Item value={theme.value}>{theme.label}</Select.Item>
          {/each}
        </Select.Content>
      </Select.Root>
    </div>
    <div class="flex items-center justify-between gap-4">
      <span class="text-sm">Mode</span>
      <Select.Root
        type="single"
        value={$themeMode}
        onValueChange={(v) => v && themeMode.set(v as ThemeMode)}
      >
        <Select.Trigger class="w-40">{modeLabel}</Select.Trigger>
        <Select.Content>
          {#each modes as mode (mode.value)}
            <Select.Item value={mode.value}>{mode.label}</Select.Item>
          {/each}
        </Select.Content>
      </Select.Root>
    </div>
  </div>

  <div class="rounded-lg border p-4 space-y-3 max-w-md mb-4">
    <h4 class="text-sm font-semibold text-muted-foreground">Access Control</h4>
    <p class="text-muted-foreground text-xs">
      {#if authStatus.enabled}
        This server is protected. Visitors must sign in with the username/password below.
      {:else}
        This server is <strong>not protected</strong>: anyone with network access can use it.
      {/if}
    </p>
    <div class="flex flex-col gap-2">
      <Label.Root for="settings-username" class="text-sm">Username</Label.Root>
      <Input id="settings-username" type="text" bind:value={username} autocomplete="off" />

      <Label.Root for="settings-password" class="text-sm">New password</Label.Root>
      <Input
        id="settings-password"
        type="password"
        bind:value={password}
        placeholder={authStatus.enabled ? "" : "new password"}
        autocomplete="new-password"
      />

      <Label.Root for="settings-password-confirm" class="text-sm">Confirm password</Label.Root>
      <Input
        id="settings-password-confirm"
        type="password"
        bind:value={confirmPassword}
        autocomplete="new-password"
      />

      {#if authError}
        <p class="text-destructive text-sm">{authError}</p>
      {/if}

      <div>
        <Button onclick={() => void handleSaveAuth()} disabled={authSaving}>
          {authSaving ? "Saving..." : "Save"}
        </Button>
      </div>
    </div>
  </div>

  <div class="rounded-lg border p-4 space-y-3 max-w-2xl mb-4">
    <h4 class="text-sm font-semibold text-muted-foreground">API Keys</h4>
    <p class="text-muted-foreground text-xs">
      Keys grant programmatic access (curl, SDKs) as an alternative to the username/password above.
    </p>

    {#if generatedKey}
      <div class="p-3 rounded-md border border-warning bg-warning/10">
        <p class="text-sm font-semibold mb-1">Copy this key now: it will not be shown again.</p>
        <div class="flex items-center gap-2">
          <code class="flex-1 min-w-0 break-all text-sm">{generatedKey}</code>
          <Button variant="outline" size="sm" onclick={() => void copyGeneratedKey()}>{generatedKeyCopied ? "Copied!" : "Copy"}</Button>
          <Button variant="outline" size="sm" onclick={dismissGeneratedKey}>Dismiss</Button>
        </div>
      </div>
    {/if}

    <div class="flex items-center gap-2">
      <Input type="text" class="max-w-64" placeholder="Label (optional)" bind:value={newKeyLabel} />
      <Button onclick={() => void handleGenerateKey()}>Generate key</Button>
    </div>

    {#if apiKeysError}
      <p class="text-destructive text-sm">{apiKeysError}</p>
    {/if}

    <table class="w-full text-sm">
      <thead>
        <tr class="text-left text-muted-foreground">
          <th>Label</th>
          <th>Key</th>
          <th>Created</th>
          <th><span class="sr-only">Actions</span></th>
        </tr>
      </thead>
      <tbody>
        {#each apiKeys as entry, i (entry.id || `${entry.maskedKey}-${i}`)}
          <tr class="border-t">
            <td>{entry.label || "-"}</td>
            <td><code>{entry.maskedKey}</code></td>
            <td>{entry.createdAt ? new Date(entry.createdAt).toLocaleString() : "-"}</td>
            <td class="whitespace-nowrap text-right">
              {#if entry.id}
                <Button variant="outline" size="sm" onclick={() => void handleCopyExistingKey(entry)}>
                  {copiedRowId === entry.id ? "Copied!" : "Copy"}
                </Button>
                <Button variant="outline" size="sm" class="ml-1" onclick={() => void handleDeleteKey(entry)}>Delete</Button>
              {/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>

  <div class="rounded-lg border p-4 space-y-3 max-w-md mb-4">
    <h4 class="text-sm font-semibold text-muted-foreground">HuggingFace token</h4>
    <p class="text-muted-foreground text-xs">
      {#if hubTokenConfigured}
        A token is configured and used for gated or rate-limited HuggingFace repos.
      {:else}
        No token configured. Public repos work without one; gated repos need it.
      {/if}
    </p>
    <div class="flex flex-col gap-2">
      <Label.Root for="settings-hub-token" class="text-sm">New token</Label.Root>
      <Input
        id="settings-hub-token"
        type="password"
        bind:value={hubToken}
        placeholder={hubTokenConfigured ? "Leave blank and save to clear" : "hf_..."}
        autocomplete="off"
      />

      {#if hubTokenError}
        <p class="text-destructive text-sm">{hubTokenError}</p>
      {/if}

      <div>
        <Button onclick={() => void handleSaveHubToken()} disabled={hubTokenSaving}>
          {hubTokenSaving ? "Saving..." : "Save"}
        </Button>
      </div>
    </div>
  </div>

  <div class="rounded-lg border p-4 space-y-3 max-w-md mb-4">
    <h4 class="text-sm font-semibold text-muted-foreground">Models page</h4>
    <div class="flex items-start justify-between gap-4">
      <div>
        <Label.Root for="show-capability-tags" class="text-sm">Show capability tags</Label.Root>
        <p class="text-muted-foreground text-xs">
          Show all capability badges next to each model, mirroring the Details tab
          (vision, tools, context window, and more).
        </p>
      </div>
      <Switch.Root
        id="show-capability-tags"
        checked={$showCapabilityTags}
        onCheckedChange={(v) => showCapabilityTags.set(v)}
      />
    </div>
  </div>

  <div class="rounded-lg border p-4 space-y-3 max-w-md mb-4">
    <h4 class="text-sm font-semibold text-muted-foreground">Chat</h4>
    <div class="flex items-start justify-between gap-4">
      <div>
        <Label.Root for="show-generation-stats" class="text-sm">Show generation stats</Label.Root>
        <p class="text-muted-foreground text-xs">
          Show tokens, time, and speed for Playground and Docs agent responses.
        </p>
      </div>
      <Switch.Root
        id="show-generation-stats"
        checked={$showGenerationStats}
        onCheckedChange={(v) => showGenerationStats.set(v)}
      />
    </div>
  </div>

  <div class="rounded-lg border p-4 space-y-3 max-w-md mb-4">
    <h4 class="text-sm font-semibold text-muted-foreground">Privacy</h4>
    <div class="flex items-start justify-between gap-4">
      <div>
        <Label.Root for="incognito" class="text-sm">Incognito</Label.Root>
        <p class="text-muted-foreground text-xs">
          Don't capture inference requests. Needs the no-capture grant.
        </p>
      </div>
      <Switch.Root id="incognito" checked={$incognito} onCheckedChange={(v) => incognito.set(v)} />
    </div>
  </div>

  <div class="rounded-lg border p-4 space-y-2 max-w-md">
    <h4 class="text-sm font-semibold text-muted-foreground">Build Information</h4>
    <dl class="text-sm space-y-1">
      <div class="flex justify-between gap-4">
        <dt class="text-muted-foreground">Event Stream</dt>
        <dd class="font-medium">{$connectionState ?? "unknown"}</dd>
      </div>
      <div class="flex justify-between gap-4">
        <dt class="text-muted-foreground">Version</dt>
        <dd class="font-medium">{$versionInfo?.version ?? "unknown"}</dd>
      </div>
      <div class="flex justify-between gap-4">
        <dt class="text-muted-foreground">Commit Hash</dt>
        <dd class="font-medium">{$versionInfo?.commit?.substring(0, 7) ?? "unknown"}</dd>
      </div>
      <div class="flex justify-between gap-4">
        <dt class="text-muted-foreground">Build Date</dt>
        <dd class="font-medium">{$versionInfo?.build_date ?? "unknown"}</dd>
      </div>
    </dl>
  </div>
</div>
