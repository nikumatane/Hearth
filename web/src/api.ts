export type MetricPoint = {
  at: string;
  value: number;
};

export type Game = {
  id: string;
  name: string;
  shortName: string;
  state: "running" | "stopped" | "starting" | "stopping" | "error";
  version: string;
  versionSource?: string;
  availableVersion?: string;
  updateAvailable: boolean;
  updateSupported: boolean;
  backupSupported: boolean;
  backupRequiresStopped: boolean;
  updateRequiresUnsafeStop: boolean;
  versionCheck?: "unchecked" | "checking" | "current" | "update_available" | "unavailable";
  playersOnline: number;
  playersMax: number;
  playersMaxKnown: boolean;
  playersAvailable: boolean;
  playersSource?: string;
  players?: Array<{ name: string }>;
  uptimeSeconds: number;
  cpuPercent: number;
  memoryGB: number;
  port: number;
  saveId?: string;
  saveDetection?: string;
  lastBackupAt?: string;
  cpuHistory: MetricPoint[];
  memoryHistory: MetricPoint[];
  tags: string[];
  restEnabled: boolean;
  restAvailable: boolean;
};

export type ModDescriptor = {
  id: string;
  gameId: string;
  name: string;
  source: "official_package" | "steam_workshop" | "existing";
  sourceReference: string;
  version?: string;
  enabled: boolean;
  ownership: "hearth" | "external";
  compatibility: "supported" | "unsupported" | "unknown";
  dependencies: string[];
  warnings: string[];
};

export type ModInventory = {
  gameId: string;
  revision: string;
  managed: boolean;
  mods: ModDescriptor[];
  warnings: string[];
  scannedAt: string;
};

export type WorkshopItem = {
  id: string;
  appId: string;
  title: string;
  creatorId?: string;
  fileSize: number;
  updatedAt?: string;
  workshopUrl: string;
};

export type ModAction = "adopt" | "enable" | "disable" | "remove";

export type ModChangePlan = {
  gameId: string;
  inventoryRevision: string;
  changes: Array<{
    action: ModAction;
    modId: string;
    fromVersion?: string;
    toVersion?: string;
    requiresStopped: boolean;
    requiresBackup: boolean;
    warnings: string[];
  }>;
  createdAt: string;
};

export type ModMutationResult = {
  plan: ModChangePlan;
  activityId: string;
};

export type Activity = {
  id: string;
  gameId?: string;
  action?: string;
  title: string;
  detail: string;
  status: "success" | "neutral" | "warning" | "running" | "error";
  stage?: string;
  progress?: number;
  createdAt: string;
  updatedAt?: string;
  logs?: LogRef[];
};

export type LogRef = {
  id: string;
  label: string;
};

export type Overview = {
  host: {
    cpuPercent: number;
    memoryPercent: number;
    memoryUsedGB: number;
    memoryTotalGB: number;
    diskPercent: number;
    diskUsedGB: number;
    diskTotalGB: number;
    loadOne: number;
    cpuHistory: MetricPoint[];
    memoryHistory: MetricPoint[];
  };
  games: Game[];
  activities: Activity[];
  updatedAt: string;
};

export type Setting = {
  key: string;
  label: string;
  description: string;
  type: "text" | "password" | "number" | "boolean" | "select";
  value: string | number | boolean;
  default: string | number | boolean;
  min?: number;
  max?: number;
  step?: number;
  options?: Array<{ label: string; value: string }>;
  sensitive?: boolean;
  risk?: "performance" | "disk" | "security" | "worldgen" | "";
  applyMode?: "restart" | "regenerate";
  memberEditable?: boolean;
  restartRequired: boolean;
  configured: boolean;
};

export type SettingGroup = {
  id: string;
  label: string;
  description: string;
  settings: Setting[];
};

export type PalworldSettings = {
  version: string;
  revision: string;
  groups: SettingGroup[];
  raw: string;
  lastModified: string;
};

export type PalworldSettingsPatch = {
  revision: string;
  changes: Record<string, string | number | boolean>;
};

export type Permission =
  | "game.control"
  | "game.update"
  | "game.backup"
  | "palworld.settings.gameplay";

export type Session = {
  authenticated: boolean;
  name?: string;
  role?: "admin" | "member";
  credentialId?: string;
  permissions?: Permission[];
  version: string;
};

export type MemberCredential = {
  id: string;
  permissions: Permission[];
  createdAt: string;
  updatedAt: string;
  lastUsedAt?: string;
};

export type LoginAuditEntry = {
  id: string;
  ip: string;
  credentialId: string;
  role?: "admin" | "member";
  success: boolean;
  reason?: string;
  event?: "login" | "attack_limited" | "attack_blocked";
  severity?: "warning" | "critical";
  attemptCount?: number;
  knownDevice?: boolean;
  ruleId?: string;
  ruleKind?: "allow" | "deny";
  createdAt: string;
};

export type OperationAuditEntry = {
  id: string;
  event: "member_created" | "member_updated" | "member_deleted" | "ip_rule_added" | "ip_rule_removed" |
    "game_adopted" | "game_install_started" | "palworld_mod_installed" | "palworld_mod_updated" | "palworld_mod_change_started" |
    "dst_token_updated" | "system_settings_updated" |
    "panel_update_checked" | "panel_update_started" | "panel_update_succeeded" |
    "panel_update_rolled_back" | "panel_update_failed";
  actorCredentialId: string;
  actorRole: "admin" | "member";
  actorIp: string;
  targetType: "member" | "ip_rule" | "game" | "system";
  targetId?: string;
  targetIp?: string;
  ruleKind?: "allow" | "deny";
  updateVersion?: string;
  previousVersion?: string;
  detail?: string;
  expiresAt?: string;
  passwordChanged?: boolean;
  permissionsChanged?: boolean;
  currentPermissions?: Permission[];
  success: boolean;
  createdAt: string;
};

export type IPRule = {
  id: string;
  ip: string;
  kind: "allow" | "deny";
  note?: string;
  createdBy: string;
  createdAt: string;
  expiresAt?: string;
  hitCount: number;
  lastHitAt?: string;
};

export type ConfigAuditChange = {
  key: string;
  label: string;
  before?: string;
  after?: string;
  sensitive?: boolean;
};

export type ConfigAuditEntry = {
  id: string;
  gameId: string;
  source: string;
  credentialId: string;
  role: "admin" | "member";
  ip: string;
  revisionBefore: string;
  revisionAfter: string;
  changes: ConfigAuditChange[];
  createdAt: string;
};

export type WorldOptionDocument = {
  worldId: string;
  revision: string;
  lastModified: string;
  data: string;
};

export type DSTConfigFile = {
  id: "cluster" | "master" | "caves" | "master-world" | "caves-world";
  name: string;
  format: "ini" | "worldgen";
  exists: boolean;
  revision: string;
  lastModified: string;
  content: string;
};

export type DSTConfigDocument = {
  revision: string;
  lastModified: string;
  files: DSTConfigFile[];
};

export type DSTSettings = {
  version: string;
  revision: string;
  groups: SettingGroup[];
  lastModified: string;
};

export type DSTWorldShard = {
  id: "master" | "caves";
  name: string;
  preset: string;
  configured: boolean;
  groups: SettingGroup[];
};

export type DSTWorldSettings = {
  version: string;
  revision: string;
  shards: DSTWorldShard[];
  lastModified: string;
};

export type LogFile = {
  id: string;
  label: string;
  updatedAt: string;
  content?: string;
  truncated: boolean;
};

export type Logs = {
  activities: Activity[];
  files: LogFile[];
};

export type GameCandidate = {
  id: string;
  installDir: string;
  clusterDir?: string;
  clusterTokenPresent: boolean;
  steamCmd?: string;
  settingsPresent: boolean;
  canAdopt: boolean;
  detail: string;
};

export type ManagedGame = {
  id: string;
  name: string;
  shortName: string;
  support: "available" | "planned";
  state: "managed" | "detected" | "not_installed" | "installing" | "error";
  detail: string;
  installDir?: string;
  clusterDir?: string;
  steamCmd?: string;
  clusterTokenConfigured: boolean;
  canInstall: boolean;
  canAdopt: boolean;
  candidates?: GameCandidate[];
  activeTaskId?: string;
  suggestedClusterDir?: string;
};

export type InstallGameOptions = {
  steamCmdRoot: string;
  dst?: {
    clusterDir: string;
    clusterName: string;
    clusterToken?: string;
  };
};

export type SystemSettings = {
  revision: string;
  installRoot: string;
  steamCmdRoot: string;
  discoveryRoots: string[];
  backupRetentionDays: number;
  backupMaxTotalGB: number;
  shutdownWaitSeconds: number;
  steamCmdNoProgressMinutes: number;
  palworldPort: number;
  secureCookies: boolean;
  trustedProxyCidrs: string[];
  updateChannel: "stable" | "prerelease";
  restartRequired: boolean;
};

export type Management = {
  games: ManagedGame[];
  settings: SystemSettings;
};

export type PanelUpdateStatus = {
  currentVersion: string;
  latestVersion?: string;
  channel: "stable" | "prerelease";
  state: "idle" | "checking" | "ready" | "preparing" | "succeeded" | "rolled_back" | "failed";
  stage: string;
  progress: number;
  updateAvailable: boolean;
  canApply: boolean;
  checkedAt?: string;
  message?: string;
};

class APIError extends Error {
  status: number;

  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const hasBody = init?.body !== undefined && init.body !== null;
  const isFormData = typeof FormData !== "undefined" && init?.body instanceof FormData;
  const response = await fetch(path, {
    credentials: "same-origin",
    ...init,
    headers: {
      ...(hasBody && !isFormData ? { "Content-Type": "application/json" } : {}),
      ...init?.headers
    }
  });
  if (!response.ok) {
    const body = await response.json().catch(() => ({ error: "请求失败" }));
    throw new APIError(response.status, body.error ?? "请求失败");
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return response.json() as Promise<T>;
}

export const api = {
  session: () => request<Session>("/api/v1/session"),
  login: (password: string) =>
    request<Session>("/api/v1/session", {
      method: "POST",
      body: JSON.stringify({ password })
    }),
  logout: () => request<void>("/api/v1/session", { method: "DELETE" }),
  overview: () => request<Overview>("/api/v1/overview"),
  game: (id: string) => request<Game>(`/api/v1/games/${id}`),
  modInventory: (id: string) =>
    request<ModInventory>(`/api/v1/games/${encodeURIComponent(id)}/mods`),
  lookupWorkshopMod: (id: string, reference: string) =>
    request<WorkshopItem>(`/api/v1/games/${encodeURIComponent(id)}/mods/workshop/lookup`, {
      method: "POST",
      body: JSON.stringify({ reference })
    }),
  installWorkshopMod: (id: string, workshopId: string, packageFile: File, update?: { modId: string; revision: string }) => {
    const form = new FormData();
    form.set("workshopId", workshopId);
    form.set("confirm", "true");
    form.set("package", packageFile, packageFile.name);
    if (update) {
      form.set("modId", update.modId);
      form.set("inventoryRevision", update.revision);
    }
    return request<ModInventory>(`/api/v1/games/${encodeURIComponent(id)}/mods/workshop/${update ? "update" : "install"}`, {
      method: "POST",
      body: form
    });
  },
  planModChange: (id: string, action: ModAction, modId: string, inventoryRevision: string) =>
    request<ModChangePlan>(`/api/v1/games/${encodeURIComponent(id)}/mods/plan`, {
      method: "POST",
      body: JSON.stringify({ action, modId, inventoryRevision })
    }),
  applyModChange: (
    id: string,
    action: ModAction,
    modId: string,
    inventoryRevision: string,
    startAndVerify = false
  ) =>
    request<ModMutationResult>(`/api/v1/games/${encodeURIComponent(id)}/mods/apply`, {
      method: "POST",
      body: JSON.stringify({ action, modId, inventoryRevision, startAndVerify, confirm: true })
    }),
  action: (id: string, action: string, allowUnsafe = false) =>
    request<Activity>(`/api/v1/games/${id}/actions`, {
      method: "POST",
      body: JSON.stringify({ action, allowUnsafe })
    }),
  palworldSettings: () =>
    request<PalworldSettings>("/api/v1/games/palworld/settings"),
  updatePalworldSettings: (patch: PalworldSettingsPatch) =>
    request<PalworldSettings>("/api/v1/games/palworld/settings", {
      method: "PATCH",
      body: JSON.stringify(patch)
    }),
  worldOption: () =>
    request<WorldOptionDocument>("/api/v1/games/palworld/world-option"),
  updateWorldOption: (document: WorldOptionDocument) =>
    request<WorldOptionDocument>("/api/v1/games/palworld/world-option", {
      method: "PUT",
      body: JSON.stringify(document)
    }),
  dstConfig: () =>
    request<DSTConfigDocument>("/api/v1/games/dont-starve-together/config"),
  updateDSTConfig: (patch: { revision: string; files: Record<string, string> }) =>
    request<DSTConfigDocument>("/api/v1/games/dont-starve-together/config", {
      method: "PUT",
      body: JSON.stringify(patch)
    }),
  dstSettings: () =>
    request<DSTSettings>("/api/v1/games/dont-starve-together/settings"),
  updateDSTSettings: (patch: { revision: string; changes: Record<string, unknown> }) =>
    request<DSTSettings>("/api/v1/games/dont-starve-together/settings", {
      method: "PATCH",
      body: JSON.stringify(patch)
    }),
  dstWorldSettings: () =>
    request<DSTWorldSettings>("/api/v1/games/dont-starve-together/world-settings"),
  updateDSTWorldSettings: (patch: { revision: string; changes: Record<string, unknown> }) =>
    request<DSTWorldSettings>("/api/v1/games/dont-starve-together/world-settings", {
      method: "PATCH",
      body: JSON.stringify(patch)
    }),
  logs: () => request<Logs>("/api/v1/logs"),
  log: (id: string) => request<LogFile>(`/api/v1/logs/${encodeURIComponent(id)}`),
  members: () =>
    request<{ members: MemberCredential[] }>("/api/v1/access/members"),
  createMember: (password: string, permissions: Permission[]) =>
    request<MemberCredential>("/api/v1/access/members", {
      method: "POST",
      body: JSON.stringify({ password, permissions })
    }),
  updateMember: (
    id: string,
    update: { password?: string; permissions?: Permission[] }
  ) =>
    request<MemberCredential>(`/api/v1/access/members/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(update)
    }),
  deleteMember: (id: string) =>
    request<void>(`/api/v1/access/members/${encodeURIComponent(id)}`, {
      method: "DELETE"
    }),
  loginAudit: () =>
    request<{ entries: LoginAuditEntry[] }>("/api/v1/access/audit"),
  operationAudit: () =>
    request<{ entries: OperationAuditEntry[] }>("/api/v1/access/operation-audit"),
  configAudit: () =>
    request<{ entries: ConfigAuditEntry[] }>("/api/v1/access/config-audit"),
  ipRules: () =>
    request<{ rules: IPRule[] }>("/api/v1/access/ip-rules"),
  createIPRule: (
    ip: string,
    kind: IPRule["kind"],
    options: {
      note?: string;
      expiresInHours?: number;
      permanent?: boolean;
      confirmCurrentIp?: boolean;
    } = {}
  ) =>
    request<IPRule>("/api/v1/access/ip-rules", {
      method: "POST",
      body: JSON.stringify({ ip, kind, ...options })
    }),
  deleteIPRule: (id: string) =>
    request<void>(`/api/v1/access/ip-rules/${encodeURIComponent(id)}`, {
      method: "DELETE"
    }),
  management: () => request<Management>("/api/v1/system/management"),
  refreshDiscovery: () =>
    request<Management>("/api/v1/system/discovery", { method: "POST" }),
  adoptGame: (id: string, candidateId: string) =>
    request<ManagedGame>(`/api/v1/system/games/${encodeURIComponent(id)}/adopt`, {
      method: "POST",
      body: JSON.stringify({ candidateId, confirm: true })
    }),
  installGame: (id: string, options: InstallGameOptions) =>
    request<Activity>(`/api/v1/system/games/${encodeURIComponent(id)}/install`, {
      method: "POST",
      body: JSON.stringify({ ...options, confirm: true })
    }),
  updateDSTToken: (token: string) =>
    request<ManagedGame>("/api/v1/system/games/dont-starve-together/cluster-token", {
      method: "PUT",
      body: JSON.stringify({ token })
    }),
  updateSystemSettings: (settings: SystemSettings) =>
    request<SystemSettings>("/api/v1/system/settings", {
      method: "PATCH",
      body: JSON.stringify({
        revision: settings.revision,
        installRoot: settings.installRoot,
        steamCmdRoot: settings.steamCmdRoot,
        discoveryRoots: settings.discoveryRoots,
        backupRetentionDays: settings.backupRetentionDays,
        backupMaxTotalGB: settings.backupMaxTotalGB,
        shutdownWaitSeconds: settings.shutdownWaitSeconds,
        steamCmdNoProgressMinutes: settings.steamCmdNoProgressMinutes,
        palworldPort: settings.palworldPort,
        secureCookies: settings.secureCookies,
        trustedProxyCidrs: settings.trustedProxyCidrs,
        updateChannel: settings.updateChannel
      })
    }),
  panelUpdate: (signal?: AbortSignal) => request<PanelUpdateStatus>("/api/v1/system/update", { signal }),
  checkPanelUpdate: () =>
    request<PanelUpdateStatus>("/api/v1/system/update/check", { method: "POST" }),
  applyPanelUpdate: (version: string) =>
    request<PanelUpdateStatus>("/api/v1/system/update/apply", {
      method: "POST",
      body: JSON.stringify({ version, confirm: true })
    })
};

export function isUnauthorized(error: unknown): boolean {
  return error instanceof APIError && error.status === 401;
}
