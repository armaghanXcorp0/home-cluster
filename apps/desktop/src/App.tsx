import { useCallback, useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { BrandMark, StatusDot } from "./shared";
import { formatBytes, formatPercent } from "./lib/format.js";
import { disable as disableAutostart, enable as enableAutostart, isEnabled as isAutostartEnabled } from "@tauri-apps/plugin-autostart";

type Screen = "overview" | "create" | "join" | "devices" | "resources" | "storage" | "workloads";
type GPUDevice = { name: string; vendor: string; device_id?: string; bus_id?: string; driver?: string; driver_version?: string; vram_total_bytes?: number; vram_used_bytes?: number; utilization_percent?: number; temperature_celsius?: number; detection_source: string };
type ResourceSnapshot = {
  collected_at_utc: string;
  cpu: { utilization_percent: number; logical_processors: number };
  memory: { total_bytes: number; available_bytes: number; used_bytes: number; used_percent: number };
  disks: Array<{ name: string; mount_point: string; filesystem?: string; total_bytes: number; free_bytes: number; available_bytes: number; used_bytes: number; used_percent: number }>;
  network: { available: boolean; interface_count: number; received_bytes: number; sent_bytes: number } | null;
  gpus?: GPUDevice[];
  warnings: string[];
};
type PairingInvitation = { id: string; cluster_id: string; token: string; created_at_utc: string; expires_at_utc: string; authority_public_key: string; signature: string; endpoint: string; endpoints?: string[]; port: number };
type PendingDevice = { request_id: string; device_id: string; device_name: string; requested_at_utc: string; expires_at_utc: string };
type MemberDevice = { device_id: string; device_name?: string; status: string; online?: boolean; last_seen_utc?: string; resource_snapshot?: ResourceSnapshot | null };
type ResourceSharingState = { is_member: boolean; enabled: boolean };
type JoinResult = { status: string; request_id?: string; cluster_id?: string; device_id?: string; device_name?: string };
type AgentHealth = { status: string; protocol: string; agent_version: string; server_time_utc: string };
type HostInventory = { hostname: string; operating_system: string; architecture: string; logical_processors: number; collected_at_utc: string };
type ClusterMetadata = { id: string; name: string; controller_id: string; created_at_utc: string };
type ClusterState = { configured: boolean; cluster: ClusterMetadata | null };
type NearbyCandidate = { instance: string; host_name: string; port: number; cluster_id?: string; addresses: string[] };
type ControllerConnection = { status: string; cluster_id: string; endpoint: string; checked_at_utc: string };
type ComputePolicy = { enabled: boolean; cpu_workers: number; memory_limit_bytes: number; updated_at_utc?: string };
type ComputePolicyResponse = {
  is_member: boolean;
  is_controller: boolean;
  policy: ComputePolicy;
  logical_processors: number;
  available_memory_bytes: number;
  minimum_memory_bytes: number;
  memory_limit_is_advisory: boolean;
  hard_resource_limits_available: boolean;
  resource_limit_backend: string;
  resource_limit_note: string;
};
type WorkloadTask = {
  id: string;
  kind: string;
  batch_id?: string;
  payload: { size: number; seed: number; row_start?: number; row_end?: number };
  status: "queued" | "running" | "completed" | "failed" | "cancelled" | "cancel_requested";
  created_at_utc: string;
  updated_at_utc: string;
  assigned_device_id?: string;
  assigned_controller?: boolean;
  attempts: number;
  result?: { size: number; row_start: number; row_end: number; sha256: string; operations: number; verified: boolean };
  error?: string;
};
type TrainingRun = {
  run_id: string;
  status: string;
  world_size: number;
  target_steps: number;
  auto_run: boolean;
  paused: boolean;
  next_step: number;
  completed_steps: number;
  model_sha256: string;
  checkpoint_sha256?: string;
  random_seed: number;
  dataset_sha256: string;
  last_loss?: number;
  last_gradient_norm?: number;
  current_batch_id?: string;
  last_error?: string;
  updated_at_utc: string;
};
type TrainingRuntimeDevice = {
  name: string;
  backend: string;
  memory_bytes?: number;
  execution_tested: boolean;
  execution_error?: string;
};
type TrainingRuntime = {
  status: string;
  platform: string;
  python_executable?: string;
  python_version?: string;
  pytorch_version?: string;
  distributed_available: boolean;
  gloo_available: boolean;
  nccl_available: boolean;
  cuda_version?: string;
  rocm_version?: string;
  cuda_available: boolean;
  directml_available: boolean;
  gpu_execution_tested: boolean;
  gpu_execution_backend?: string;
  devices?: TrainingRuntimeDevice[];
  cpu_training: string;
  gpu_training: string;
  notes?: string[];
  probed_at_utc: string;
};
type TransformerBenchmark = {
  status: string;
  requested_backend: string;
  backend?: string;
  device_name?: string;
  pytorch_version?: string;
  steps: number;
  batch_size: number;
  sequence_length: number;
  parameter_count?: number;
  elapsed_millis?: number;
  milliseconds_per_step?: number;
  steps_per_second?: number;
  tokens_per_second?: number;
  final_loss?: number;
  peak_memory_bytes?: number;
  note?: string;
};
type ArtifactKind = "dataset" | "model" | "checkpoint";
type ArtifactVisibility = "private" | "cluster";
type ArtifactManifest = {
  sha256: string;
  name: string;
  kind: ArtifactKind;
  visibility: ArtifactVisibility;
  size_bytes: number;
  chunk_sha256: string[];
  chunk_size: number;
  owner_device_id: string;
  created_at_utc: string;
  completed_at_utc?: string;
  complete: boolean;
};
type ArtifactProgress = {
  artifact_id: string;
  uploaded_chunks: number;
  total_chunks: number;
  phase: string;
};

type MatrixBatchSummary = {
  batch_id: string;
  size: number;
  seed: number;
  total_shards: number;
  completed_shards: number;
  status: string;
  aggregate_sha256?: string;
  operations: number;
  created_at_utc: string;
  updated_at_utc: string;
};

function countTrainingSamples(text: string): number {
  const normalized = text.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const documents: string[] = [];
  let current: string[] = [];
  const flush = () => {
    if (current.length > 0) documents.push(current.join("\n"));
    current = [];
  };
  for (const line of normalized.split("\n")) {
    if (line.trim().length === 0) flush();
    else current.push(line);
  }
  flush();
  const encoder = new TextEncoder();
  return documents.reduce((total, document) => total + Math.max(0, encoder.encode(document).length - 1), 0);
}

function App() {
  const [screen, setScreen] = useState<Screen>("overview");
  const [autostartEnabled, setAutostartEnabled] = useState(false);
  const [autostartLoading, setAutostartLoading] = useState(true);
  const [autostartError, setAutostartError] = useState("");
  const [clusterName, setClusterName] = useState("My HomeCluster");
  const [showCreateReview, setShowCreateReview] = useState(false);
  const [inviteCode, setInviteCode] = useState("");
  const [agentState, setAgentState] = useState<"unknown" | "checking" | "connected" | "unavailable">("unknown");
  const [agentHost, setAgentHost] = useState<HostInventory | null>(null);
  const [agentVersion, setAgentVersion] = useState("");
  const [agentError, setAgentError] = useState("");
  const [clusterState, setClusterState] = useState<ClusterState | null>(null);
  const [creatingCluster, setCreatingCluster] = useState(false);
  const [createError, setCreateError] = useState("");
  const [pairingInvite, setPairingInvite] = useState<PairingInvitation | null>(null);
  const [pendingDevices, setPendingDevices] = useState<PendingDevice[]>([]);
  const [memberDevices, setMemberDevices] = useState<MemberDevice[]>([]);
  const [pairingError, setPairingError] = useState("");
  const [pairingBusy, setPairingBusy] = useState(false);
  const [inviteCopied, setInviteCopied] = useState(false);
  const [joinName, setJoinName] = useState("This computer");
  const [joinTrusted, setJoinTrusted] = useState(false);
  const [joinResult, setJoinResult] = useState<JoinResult | null>(null);
  const [joinError, setJoinError] = useState("");
  const [joining, setJoining] = useState(false);
  const [checkingJoin, setCheckingJoin] = useState(false);
  const [nearbyCandidates, setNearbyCandidates] = useState<NearbyCandidate[]>([]);
  const [discovering, setDiscovering] = useState(false);
  const [discoveryError, setDiscoveryError] = useState("");
  const [controllerConnection, setControllerConnection] = useState<ControllerConnection | null>(null);
  const [checkingController, setCheckingController] = useState(false);
  const [controllerError, setControllerError] = useState("");
  const [resourceSnapshot, setResourceSnapshot] = useState<ResourceSnapshot | null>(null);
  const [resourceLoading, setResourceLoading] = useState(false);
  const [resourceError, setResourceError] = useState("");
  const [clusterMembers, setClusterMembers] = useState<MemberDevice[]>([]);
  const [resourceSharingIsMember, setResourceSharingIsMember] = useState(false);
  const [resourceSharingEnabled, setResourceSharingEnabledState] = useState(false);
  const [resourceSharingLoading, setResourceSharingLoading] = useState(false);
  const [resourceSharingError, setResourceSharingError] = useState("");
  const [leavingCluster, setLeavingCluster] = useState(false);
  const [computePolicy, setComputePolicy] = useState<ComputePolicy | null>(null);
  const [computeCapacity, setComputeCapacity] = useState<ComputePolicyResponse | null>(null);
  const [computeCpuWorkers, setComputeCpuWorkers] = useState(1);
  const [computeMemoryMB, setComputeMemoryMB] = useState(256);
  const [computeSaving, setComputeSaving] = useState(false);
  const [computeError, setComputeError] = useState("");
  const [controllerBackupPassphrase, setControllerBackupPassphrase] = useState("");
  const [controllerBackupBusy, setControllerBackupBusy] = useState(false);
  const [controllerBackupError, setControllerBackupError] = useState("");
  const [controllerBackupMessage, setControllerBackupMessage] = useState("");
  const [workloadTasks, setWorkloadTasks] = useState<WorkloadTask[]>([]);
  const [workloadBatches, setWorkloadBatches] = useState<MatrixBatchSummary[]>([]);
  const [workloadLoading, setWorkloadLoading] = useState(false);
  const [workloadBusy, setWorkloadBusy] = useState(false);
  const [workloadError, setWorkloadError] = useState("");
  const [matrixSize, setMatrixSize] = useState(32);
  const [matrixSeed, setMatrixSeed] = useState(42);
  const [trainingText, setTrainingText] = useState("hello homecluster. this is a tiny byte-level language model training test.");
  const [trainingWorldSize, setTrainingWorldSize] = useState(1);
  const [trainingTargetSteps, setTrainingTargetSteps] = useState(20);
  const [trainingRunId, setTrainingRunId] = useState("homecluster-demo-run");
  const [trainingCheckpointSha, setTrainingCheckpointSha] = useState("");
  const [trainingRuns, setTrainingRuns] = useState<TrainingRun[]>([]);
  const [onlineTrainingWorkers, setOnlineTrainingWorkers] = useState(0);
  const [trainingRunsError, setTrainingRunsError] = useState("");
  const [trainingRuntime, setTrainingRuntime] = useState<TrainingRuntime | null>(null);
  const [trainingRuntimeLoading, setTrainingRuntimeLoading] = useState(false);
  const [trainingRuntimeError, setTrainingRuntimeError] = useState("");
  const [trainingBenchmark, setTrainingBenchmark] = useState<TransformerBenchmark | null>(null);
  const [trainingBenchmarkLoading, setTrainingBenchmarkLoading] = useState(false);
  const [trainingBenchmarkError, setTrainingBenchmarkError] = useState("");
  const [trainingBenchmarkBackend, setTrainingBenchmarkBackend] = useState<"auto" | "cpu" | "gpu">("auto");

  const [artifacts, setArtifacts] = useState<ArtifactManifest[]>([]);
  const [remoteArtifacts, setRemoteArtifacts] = useState<ArtifactManifest[]>([]);
  const [artifactLoading, setArtifactLoading] = useState(false);
  const [remoteArtifactLoading, setRemoteArtifactLoading] = useState(false);
  const [artifactBusy, setArtifactBusy] = useState(false);
  const [artifactError, setArtifactError] = useState("");
  const [artifactKind, setArtifactKind] = useState<ArtifactKind>("dataset");
  const [artifactVisibility, setArtifactVisibility] = useState<ArtifactVisibility>("cluster");
  const [artifactProgress, setArtifactProgress] = useState<ArtifactProgress | null>(null);

  const refreshTrainingRuns = useCallback(async () => {
    if (agentState !== "connected") {
      setTrainingRuns([]);
      setOnlineTrainingWorkers(0);
      return;
    }
    try {
      const result = await invoke<{ runs: TrainingRun[]; online_opted_in_workers: number }>("list_tiny_lm_training_runs");
      setTrainingRuns(result.runs || []);
      setOnlineTrainingWorkers(result.online_opted_in_workers || 0);
      setTrainingRunsError("");
    } catch (error) {
      setOnlineTrainingWorkers(0);
      setTrainingRunsError(typeof error === "string" ? error : "Could not load training runs.");
    }
  }, [agentState]);

  const refreshTrainingRuntime = useCallback(async () => {
    if (agentState !== "connected") {
      setTrainingRuntimeLoading(false);
      setTrainingRuntime(null);
      setTrainingRuntimeError("Connect the local HomeCluster agent to inspect this computer's training runtime.");
      return;
    }
    setTrainingRuntimeLoading(true);
    try {
      const result = await invoke<TrainingRuntime>("get_training_runtime");
      setTrainingRuntime(result);
      setTrainingRuntimeError("");
    } catch (error) {
      setTrainingRuntimeError(typeof error === "string" ? error : "Could not inspect the local training runtime.");
    } finally {
      setTrainingRuntimeLoading(false);
    }
  }, [agentState]);

  const runTransformerBenchmark = async () => {
    setTrainingBenchmarkLoading(true);
    setTrainingBenchmarkError("");
    setTrainingBenchmark(null);
    try {
      const result = await invoke<TransformerBenchmark>("run_transformer_benchmark", {
        backend: trainingBenchmarkBackend,
        steps: 3,
      });
      setTrainingBenchmark(result);
    } catch (error) {
      setTrainingBenchmarkError(typeof error === "string" ? error : "The local Transformer benchmark could not run.");
    } finally {
      setTrainingBenchmarkLoading(false);
    }
  };

  const refreshComputePolicy = useCallback(async () => {
    try {
      const response = await invoke<ComputePolicyResponse>("get_compute_policy");
      setComputeCapacity(response);
      setComputePolicy(response.policy);
      setComputeCpuWorkers(Math.max(1, response.policy.cpu_workers || 1));
      setComputeMemoryMB(Math.max(64, Math.round((response.policy.memory_limit_bytes || (256 * 1024 * 1024)) / 1048576)));
      setComputeError("");
    } catch (error) {
      setComputeError(typeof error === "string" ? error : "Could not read this computer's compute contribution settings.");
    }
  }, []);

  const refreshWorkloads = async () => {
    if (agentState !== "connected" || !clusterState?.configured) return;
    setWorkloadLoading(true);
    try {
      const response = await invoke<{ tasks: WorkloadTask[]; batches: MatrixBatchSummary[] }>("list_workload_tasks");
      setWorkloadTasks(response.tasks ?? []);
      setWorkloadBatches(response.batches ?? []);
      setWorkloadError("");
    } catch (error) {
      setWorkloadError(typeof error === "string" ? error : "Could not load the cluster workload queue.");
    } finally {
      setWorkloadLoading(false);
    }
  };

  const refreshArtifacts = useCallback(async () => {
    if (agentState !== "connected") return;
    setArtifactLoading(true);
    try {
      const response = await invoke<{ artifacts: ArtifactManifest[] }>("list_artifacts");
      setArtifacts(response.artifacts ?? []);
      setArtifactError("");
    } catch (error) {
      setArtifactError(typeof error === "string" ? error : "Could not load local artifacts.");
    } finally {
      setArtifactLoading(false);
    }
  }, [agentState]);

  const refreshRemoteArtifacts = useCallback(async () => {
    if (agentState !== "connected" || !resourceSharingIsMember) {
      setRemoteArtifacts([]);
      return;
    }
    setRemoteArtifactLoading(true);
    try {
      const response = await invoke<{ artifacts: ArtifactManifest[] }>("list_remote_artifacts");
      setRemoteArtifacts(response.artifacts ?? []);
    } catch (error) {
      setArtifactError(typeof error === "string" ? error : "Could not reach the paired controller's artifact catalog.");
    } finally {
      setRemoteArtifactLoading(false);
    }
  }, [agentState, resourceSharingIsMember]);

  const stageArtifact = async () => {
    setArtifactBusy(true);
    setArtifactError("");
    setArtifactProgress(null);
    try {
      const selectedPath = await invoke<string | null>("pick_artifact_file");
      if (!selectedPath) return;
      await invoke<ArtifactManifest>("stage_artifact_file", {
        filePath: selectedPath,
        kind: artifactKind,
        visibility: artifactVisibility
      });
      await refreshArtifacts();
    } catch (error) {
      setArtifactError(typeof error === "string" ? error : "Could not import this file into HomeCluster.");
    } finally {
      setArtifactBusy(false);
      setArtifactProgress(null);
    }
  };

  const publishArtifact = async (artifactId: string) => {
    setArtifactBusy(true);
    setArtifactError("");
    try {
      await invoke<ArtifactManifest>("publish_artifact", { artifactId });
      await refreshArtifacts();
      await refreshRemoteArtifacts();
    } catch (error) {
      setArtifactError(typeof error === "string" ? error : "Could not publish this artifact to the controller.");
    } finally {
      setArtifactBusy(false);
    }
  };

  const syncArtifact = async (artifactId: string) => {
    setArtifactBusy(true);
    setArtifactError("");
    try {
      await invoke<ArtifactManifest>("sync_artifact", { artifactId });
      await refreshArtifacts();
      await refreshRemoteArtifacts();
    } catch (error) {
      setArtifactError(typeof error === "string" ? error : "Could not download and verify this artifact.");
    } finally {
      setArtifactBusy(false);
    }
  };

  const removeArtifact = async (artifactId: string) => {
    if (!window.confirm("Delete this local artifact? This does not delete a copy already published on another computer.")) return;
    setArtifactBusy(true);
    setArtifactError("");
    try {
      await invoke("delete_artifact", { artifactId });
      await refreshArtifacts();
    } catch (error) {
      setArtifactError(typeof error === "string" ? error : "Could not delete this local artifact.");
    } finally {
      setArtifactBusy(false);
    }
  };


  const exportControllerBackup = async () => {
    setControllerBackupBusy(true);
    setControllerBackupError("");
    setControllerBackupMessage("");
    try {
      const path = await invoke<string | null>("export_controller_backup", { passphrase: controllerBackupPassphrase });
      if (path) setControllerBackupMessage(`Encrypted controller backup saved to ${path}`);
      setControllerBackupPassphrase("");
    } catch (error) {
      setControllerBackupError(typeof error === "string" ? error : "Could not export the controller backup.");
    } finally {
      setControllerBackupBusy(false);
    }
  };

  const restoreControllerBackup = async () => {
    if (!window.confirm("Restore the cluster identity and controller state from this backup? This only works on a computer with no existing HomeCluster cluster configured.")) return;
    setControllerBackupBusy(true);
    setControllerBackupError("");
    setControllerBackupMessage("");
    try {
      const result = await invoke<{ restored: boolean; cluster?: { name: string; id: string } }>("restore_controller_backup", { passphrase: controllerBackupPassphrase });
      if (result.restored) {
        const nextState = await invoke<ClusterState>("get_cluster");
        setClusterState(nextState);
        await refreshComputePolicy();
        setControllerBackupMessage(`Restored controller for ${result.cluster?.name ?? "your cluster"}. Re-sync shared artifacts from another approved computer.`);
      }
      setControllerBackupPassphrase("");
    } catch (error) {
      setControllerBackupError(typeof error === "string" ? error : "Could not restore the controller backup.");
    } finally {
      setControllerBackupBusy(false);
    }
  };

  const refreshResources = useCallback(async () => {
    if (agentState !== "connected") {
      setResourceError("Connect the local HomeCluster agent to view this computer's resources.");
      return;
    }
    setResourceLoading(true);
    setResourceError("");
    try {
      const snapshot = await invoke<ResourceSnapshot>("agent_resources");
      setResourceSnapshot(snapshot);
      try {
        const sharing = await invoke<ResourceSharingState>("get_resource_sharing_state");
        setResourceSharingIsMember(sharing.is_member);
        setResourceSharingEnabledState(sharing.enabled);
        if (!sharing.is_member) setResourceSharingError("");
      } catch {
        setResourceSharingError("Could not refresh the resource-sharing preference.");
      }
      if (clusterState?.configured) {
        try {
          const response = await invoke<{ devices: MemberDevice[] }>("list_pairing_devices");
          setClusterMembers(response.devices ?? []);
        } catch {
          setClusterMembers([]);
        }
      }
    } catch (error) {
      setResourceError(typeof error === "string" ? error : "Could not read this computer's resource measurements.");
    } finally {
      setResourceLoading(false);
    }
  }, [agentState, clusterState?.configured]);

  useEffect(() => {
    if (screen !== "resources") return;
    void refreshResources();
    const timer = window.setInterval(() => void refreshResources(), 5000);
    return () => window.clearInterval(timer);
  }, [screen, refreshResources]);

  useEffect(() => {
    if (screen !== "storage") return;
    void refreshArtifacts();
    void refreshRemoteArtifacts();
    const timer = window.setInterval(() => {
      void refreshArtifacts();
      void refreshRemoteArtifacts();
    }, 15000);
    return () => window.clearInterval(timer);
  }, [screen, refreshArtifacts, refreshRemoteArtifacts]);

  useEffect(() => {
    let disposed = false;
    let unlisten: (() => void) | undefined;
    void import("@tauri-apps/api/event").then(({ listen }) =>
      listen<ArtifactProgress>("artifact-progress", (event) => {
        setArtifactProgress(event.payload);
      })
    ).then((stop) => {
      if (disposed) stop();
      else unlisten = stop;
    }).catch(() => undefined);
    return () => {
      disposed = true;
      unlisten?.();
    };
  }, []);

  useEffect(() => {
    if (screen !== "workloads") return;
    void refreshWorkloads();
    void refreshTrainingRuntime();
    void refreshTrainingRuns();
    const queueTimer = window.setInterval(() => void refreshWorkloads(), 3000);
    const trainingTimer = window.setInterval(() => void refreshTrainingRuns(), 3000);
    // GPU execution probing allocates device tensors and runs backward passes.
    // Run it once when the Workloads screen opens and only again on user request.
    return () => {
      window.clearInterval(queueTimer);
      window.clearInterval(trainingTimer);
    };
  }, [screen, agentState, clusterState?.configured, refreshTrainingRuntime, refreshTrainingRuns]);

  const checkAgent = async () => {
    setAgentState("checking");
    setAgentError("");
    try {
      await invoke<string>("ensure_agent_running");
      const health = await invoke<AgentHealth>("agent_health");
      const inventory = await invoke<HostInventory>("agent_inventory");
      const localCluster = await invoke<ClusterState>("get_cluster");
      try {
        const sharing = await invoke<ResourceSharingState>("get_resource_sharing_state");
        setResourceSharingIsMember(sharing.is_member);
        setResourceSharingEnabledState(sharing.enabled);
        setResourceSharingError("");
      } catch {
        setResourceSharingIsMember(false);
        setResourceSharingEnabledState(false);
        setResourceSharingError("Could not read the resource-sharing preference.");
      }
      if (health.status !== "ok" || health.protocol !== "homecluster.local.v1") {
        throw new Error("The local agent returned an incompatible status.");
      }
      setAgentVersion(health.agent_version);
      setAgentHost(inventory);
      setClusterState(localCluster);
      setAgentState("connected");
    } catch (error) {
      setAgentHost(null);
      setAgentState("unavailable");
      setAgentError(typeof error === "string" ? error : "Agent is not available. Start the local HomeCluster agent and try again.");
    }
  };

  useEffect(() => {
    void checkAgent();
  }, []);

  useEffect(() => {
    void isAutostartEnabled()
      .then(setAutostartEnabled)
      .catch(() => setAutostartError("Could not read the sign-in startup setting on this computer."))
      .finally(() => setAutostartLoading(false));
  }, []);

  const updateAutostart = async (enabled: boolean) => {
    setAutostartLoading(true);
    setAutostartError("");
    try {
      if (enabled) {
        await enableAutostart();
      } else {
        await disableAutostart();
      }
      const actualSetting = await isAutostartEnabled();
      setAutostartEnabled(actualSetting);
      if (actualSetting !== enabled) {
        throw new Error("The operating system did not apply the requested startup setting.");
      }
    } catch (error) {
      setAutostartError(typeof error === "string" ? error : "Could not update the sign-in startup setting.");
    } finally {
      setAutostartLoading(false);
    }
  };

  const refreshPairing = async () => {
    setPairingError("");
    try {
      const [pending, members] = await Promise.all([
        invoke<{ pending: PendingDevice[] }>("list_pairing_pending"),
        invoke<{ devices: MemberDevice[] }>("list_pairing_devices")
      ]);
      setPendingDevices(pending.pending ?? []);
      setMemberDevices(members.devices ?? []);
    } catch (error) {
      setPairingError(typeof error === "string" ? error : "Could not load device pairing information.");
    }
  };

  const openDevices = async () => {
    setScreen("devices");
    setPairingInvite(null);
    setInviteCopied(false);
    await refreshPairing();
  };

  const createInvitation = async () => {
    setPairingBusy(true);
    setPairingError("");
    setInviteCopied(false);
    try {
      const invite = await invoke<PairingInvitation>("create_pairing_invitation");
      setPairingInvite(invite);
    } catch (error) {
      setPairingError(typeof error === "string" ? error : "Could not create an invitation.");
    } finally {
      setPairingBusy(false);
    }
  };

  const copyInvitation = async () => {
    if (!pairingInvite) return;
    try {
      await navigator.clipboard.writeText(JSON.stringify(pairingInvite, null, 2));
      setInviteCopied(true);
    } catch {
      setPairingError("Clipboard access was unavailable. Select and copy the invitation text manually.");
    }
  };

  const handlePairingAction = async (action: "approve_pairing_request" | "reject_pairing_request" | "revoke_pairing_device", id: string) => {
    setPairingBusy(true);
    setPairingError("");
    try {
      await invoke(action, action === "revoke_pairing_device" ? { deviceId: id } : { requestId: id });
      await refreshPairing();
    } catch (error) {
      setPairingError(typeof error === "string" ? error : "The device action could not be completed.");
    } finally {
      setPairingBusy(false);
    }
  };

  const createLocalCluster = async () => {
    setCreatingCluster(true);
    setCreateError("");
    try {
      const created = await invoke<ClusterState>("create_cluster", { name: clusterName.trim() });
      setClusterState(created);
      setShowCreateReview(false);
      setScreen("overview");
    } catch (error) {
      setCreateError(typeof error === "string" ? error : "Cluster could not be created. Check that the local agent is running, then try again.");
    } finally {
      setCreatingCluster(false);
    }
  };

  const openCreate = () => {
    setCreateError("");
    setClusterName("My HomeCluster");
    setShowCreateReview(false);
    setScreen("create");
  };

  const discoverNearby = async () => {
    setDiscovering(true);
    setDiscoveryError("");
    try {
      const result = await invoke<{ candidates: NearbyCandidate[] }>("discover_devices", { seconds: 4 });
      setNearbyCandidates(result.candidates ?? []);
    } catch (error) {
      setDiscoveryError(typeof error === "string" ? error : "Could not scan the local network. Check that the agent is running and multicast discovery is allowed.");
    } finally {
      setDiscovering(false);
    }
  };

  const checkControllerConnection = async () => {
    setCheckingController(true);
    setControllerError("");
    try {
      const result = await invoke<ControllerConnection>("get_controller_connection_status");
      setControllerConnection(result);
    } catch (error) {
      setControllerConnection(null);
      setControllerError(typeof error === "string" ? error : "The cluster controller could not be reached.");
    } finally {
      setCheckingController(false);
    }
  };

  const openJoin = () => {
    setInviteCode("");
    setJoinName("This computer");
    setJoinTrusted(false);
    setJoinResult(null);
    setJoinError("");
    setNearbyCandidates([]);
    setDiscoveryError("");
    setControllerConnection(null);
    setControllerError("");
    setScreen("join");
    void discoverNearby();
  };

  const submitJoin = async () => {
    setJoining(true);
    setJoinError("");
    try {
      const result = await invoke<JoinResult>("join_cluster", {
        invitationJson: inviteCode.trim(),
        deviceName: joinName.trim()
      });
      setJoinResult(result);
    } catch (error) {
      setJoinError(typeof error === "string" ? error : "Could not send the join request. Check the invitation and make sure both computers are on the same network.");
    } finally {
      setJoining(false);
    }
  };

  const refreshJoinStatus = async () => {
    setCheckingJoin(true);
    setJoinError("");
    try {
      const result = await invoke<JoinResult>("get_join_status");
      setJoinResult(result);
    } catch (error) {
      setJoinError(typeof error === "string" ? error : "Could not check the owner's approval status.");
    } finally {
      setCheckingJoin(false);
    }
  };

  const updateResourceSharing = async (enabled: boolean) => {
    setResourceSharingLoading(true);
    setResourceSharingError("");
    try {
      const result = await invoke<ResourceSharingState>("set_resource_sharing_enabled", { enabled });
      setResourceSharingIsMember(result.is_member);
      setResourceSharingEnabledState(result.enabled);
    } catch (error) {
      setResourceSharingError(typeof error === "string" ? error : "Could not update the resource-sharing setting.");
    } finally {
      setResourceSharingLoading(false);
    }
  };


  const saveComputePolicy = async () => {
    if (!computePolicy || !computeCapacity) return;
    setComputeSaving(true);
    setComputeError("");
    try {
      const memoryLimitBytes = Math.round(computeMemoryMB * 1048576);
      await invoke("set_compute_policy", {
        enabled: computePolicy.enabled,
        cpuWorkers: computeCpuWorkers,
        memoryLimitBytes
      });
      await refreshComputePolicy();
    } catch (error) {
      setComputeError(typeof error === "string" ? error : "Could not save compute contribution settings.");
    } finally {
      setComputeSaving(false);
    }
  };

  const createMatrixWorkload = async () => {
    setWorkloadBusy(true);
    setWorkloadError("");
    try {
      await invoke("create_matrix_workload", { size: matrixSize, seed: matrixSeed });
      await refreshWorkloads();
    } catch (error) {
      setWorkloadError(typeof error === "string" ? error : "Could not add the matrix benchmark to the queue.");
    } finally {
      setWorkloadBusy(false);
    }
  };

  const createTinyLMTrainingStep = async () => {
    setWorkloadBusy(true);
    setWorkloadError("");
    try {
      await invoke("create_tiny_lm_training_step", {
        runId: trainingRunId,
        seed: matrixSeed,
        worldSize: trainingWorldSize,
        text: trainingText,
      });
      await Promise.all([refreshWorkloads(), refreshTrainingRuns()]);
    } catch (error) {
      setWorkloadError(typeof error === "string" ? error : "Could not submit the tiny language-model training step.");
    } finally {
      setWorkloadBusy(false);
    }
  };

  const startTinyLMTrainingRun = async () => {
    setWorkloadBusy(true);
    setWorkloadError("");
    try {
      await invoke("start_tiny_lm_training_run", {
        runId: trainingRunId,
        seed: matrixSeed,
        worldSize: trainingWorldSize,
        text: trainingText,
        targetSteps: trainingTargetSteps,
      });
      await Promise.all([refreshWorkloads(), refreshTrainingRuns()]);
    } catch (error) {
      setWorkloadError(typeof error === "string" ? error : "Could not start automatic training.");
    } finally {
      setWorkloadBusy(false);
    }
  };

  const controlTinyLMTrainingRun = async (runId: string, action: "pause" | "resume") => {
    setWorkloadBusy(true);
    setWorkloadError("");
    try {
      await invoke("set_tiny_lm_training_run_state", { runId, action });
      await refreshTrainingRuns();
    } catch (error) {
      setWorkloadError(typeof error === "string" ? error : "Could not update the training run.");
    } finally {
      setWorkloadBusy(false);
    }
  };

  const restoreTinyLMTrainingRun = async () => {
    setWorkloadBusy(true);
    setWorkloadError("");
    try {
      const restored = await invoke<TrainingRun>("restore_tiny_lm_training_run", {
        runId: trainingRunId,
        checkpointSha256: trainingCheckpointSha.trim(),
        text: trainingText,
      });
      setTrainingRunId(restored.run_id);
      setMatrixSeed(restored.random_seed);
      setTrainingWorldSize(restored.world_size);
      await refreshTrainingRuns();
      setTrainingCheckpointSha("");
    } catch (error) {
      setWorkloadError(typeof error === "string" ? error : "Could not restore the training run from this checkpoint.");
    } finally {
      setWorkloadBusy(false);
    }
  };

  const cancelWorkload = async (taskId: string) => {
    setWorkloadBusy(true);
    setWorkloadError("");
    try {
      await invoke("cancel_workload_task", { taskId });
      await refreshWorkloads();
    } catch (error) {
      setWorkloadError(typeof error === "string" ? error : "Could not cancel this workload.");
    } finally {
      setWorkloadBusy(false);
    }
  };

  const leaveCluster = async () => {
    if (!window.confirm("Leave this cluster? The cluster owner will revoke this computer, and its saved membership credentials will be removed from this device.")) return;
    setLeavingCluster(true);
    setResourceSharingError("");
    try {
      await invoke("leave_cluster");
      setResourceSharingIsMember(false);
      setResourceSharingEnabledState(false);
      setResourceSharingError("");
      setControllerConnection(null);
    } catch (error) {
      setResourceSharingError(typeof error === "string" ? error : "Could not leave the cluster. Your membership has been kept so you can retry.");
    } finally {
      setLeavingCluster(false);
    }
  };

  const reportingMembers = clusterMembers.filter((device) => device.status === "active" && device.resource_snapshot);
  const trainingByteCount = new TextEncoder().encode(trainingText).length;
  const trainingSampleCount = countTrainingSamples(trainingText);
  const maxTrainingWorkers = Math.max(1, Math.min(onlineTrainingWorkers || 1, trainingSampleCount));
  const trainingRunIdBytes = new TextEncoder().encode(trainingRunId).length;
  const trainingCheckpointShaValid = /^[a-f0-9]{64}$/.test(trainingCheckpointSha.trim());
  const goHome = () => setScreen("overview");
  const openResources = () => {
    setResourceError("");
    void refreshComputePolicy();
    setScreen("resources");
  };
  const openStorage = () => {
    setArtifactError("");
    setScreen("storage");
  };
  const openWorkloads = () => {
    setWorkloadError("");
    setScreen("workloads");
  };

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <button className="brand-lockup" onClick={goHome} aria-label="HomeCluster overview">
          <BrandMark />
          <span className="brand-copy">
            <strong>HomeCluster</strong>
            <small>YOUR COMPUTERS. TOGETHER.</small>
          </span>
        </button>

        <div className="sidebar-section-label">WORKSPACE</div>
        <nav className="primary-nav" aria-label="Main navigation">
          <button className={screen === "overview" ? "nav-item nav-item--active" : "nav-item"} onClick={goHome}>
            <span className="nav-icon">⌂</span>
            <span>Overview</span>
          </button>
          <button className={screen === "devices" ? "nav-item nav-item--active" : "nav-item"} disabled={!clusterState?.configured || agentState !== "connected"} onClick={() => void openDevices()} title={!clusterState?.configured ? "Create a cluster first" : "Manage invitations and paired computers"}>
            <span className="nav-icon">▦</span>
            <span>My computers</span>
          </button>
          <button className={screen === "resources" ? "nav-item nav-item--active" : "nav-item"} disabled={agentState !== "connected"} onClick={openResources} title={agentState !== "connected" ? "Connect the local agent first" : "View live resources on this computer"}>
            <span className="nav-icon">◫</span>
            <span>Resources</span>
          </button>
          <button className={screen === "storage" ? "nav-item nav-item--active" : "nav-item"} disabled={agentState !== "connected"} onClick={openStorage} title={agentState !== "connected" ? "Connect the local agent first" : "Manage datasets, model files and checkpoints"} >
            <span className="nav-icon">▤</span>
            <span>Artifacts</span>
          </button>
          <button className={screen === "workloads" ? "nav-item nav-item--active" : "nav-item"} disabled={!clusterState?.configured || agentState !== "connected"} onClick={openWorkloads} title={!clusterState?.configured ? "Create a cluster first" : "Manage the cluster workload queue"}>
            <span className="nav-icon">◈</span>
            <span>Workloads</span>
          </button>
        </nav>

        <div className="sidebar-bottom">
          <div className="local-card">
            <div className="local-card-icon">⌁</div>
            <div>
              <strong>Local-first by design</strong>
              <p>Your cluster is intended to work on your own network without a cloud account.</p>
            </div>
          </div>
          <div className="sidebar-footer">
            <span>FOUNDATION BUILD</span>
            <span>v0.1.0</span>
          </div>
        </div>
      </aside>

      <main className="main-area">
        <header className="topbar">
          <div className="breadcrumb">
            <span>HomeCluster</span>
            <span className="breadcrumb-separator">/</span>
            <strong>{screen === "overview" ? "Overview" : screen === "create" ? "Create a cluster" : screen === "join" ? "Join a cluster" : screen === "resources" ? "Resources" : screen === "storage" ? "Artifacts" : screen === "workloads" ? "Workloads" : "My computers"}</strong>
          </div>
          <div className="topbar-right">
            <span className="network-label"><span className="network-pulse" /> DESKTOP · LOCAL-FIRST</span>
            <div className="avatar">HC</div>
          </div>
        </header>

        {screen === "overview" && (
          <div className="page-content">
            <section className="welcome-row">
              <div>
                <div className="eyebrow">YOUR PRIVATE COMPUTING SPACE</div>
                <h1>Your computers,<br /><span>working together.</span></h1>
                <p className="page-intro">
                  Bring your Windows and Linux computers together on your home network.
                  HomeCluster keeps setup simple and leaves you in control.
                </p>
                <div className="welcome-actions">
                  <button className="button button--primary" onClick={openCreate}>
                    <span className="button-plus">＋</span>
                    Create a cluster
                    <span className="button-arrow">→</span>
                  </button>
                  <button className="button button--secondary" onClick={openJoin}>
                    Join an existing cluster
                  </button>
                </div>
              </div>

              <div className="hero-art" aria-hidden="true">
                <div className="orbit orbit--one" />
                <div className="orbit orbit--two" />
                <div className="orbit orbit--three" />
                <div className="hero-core">
                  <BrandMark />
                  <span>HOME</span>
                  <strong>CLUSTER</strong>
                </div>
                <div className="orbit-node orbit-node--one"><span>PC</span></div>
                <div className="orbit-node orbit-node--two"><span>⌘</span></div>
                <div className="orbit-node orbit-node--three"><span>▣</span></div>
                <div className="hero-glow" />
              </div>
            </section>

            <section className="section-heading">
              <div>
                <div className="eyebrow">LIVE OVERVIEW</div>
                <h2>This computer at a glance</h2>
              </div>
              <div className="not-connected"><StatusDot tone={clusterState?.configured ? "success" : "warning"} /> {clusterState?.configured ? "Cluster ready" : "Cluster not set up"}</div>
            </section>

            <section className="metric-grid" aria-label="This computer metrics">
              <article className="metric-card">
                <div className="metric-card-top"><span>LOCAL AGENT</span><span className="metric-icon metric-icon--blue">▦</span></div>
                <strong className="metric-value">{agentState === "connected" ? "READY" : "—"}</strong>
                <p>{agentState === "connected" ? "Running on this computer" : "Waiting for the node service"}</p>
              </article>
              <article className="metric-card">
                <div className="metric-card-top"><span>PROCESSOR THREADS</span><span className="metric-icon metric-icon--violet">⌁</span></div>
                <strong className="metric-value">{agentState === "connected" && agentHost ? agentHost.logical_processors : "—"}</strong>
                <p>{agentState === "connected" ? "Logical processors on this computer" : "Unavailable until the agent connects"}</p>
              </article>
              <article className="metric-card">
                <div className="metric-card-top"><span>SHARED STORAGE</span><span className="metric-icon metric-icon--teal">▤</span></div>
                <strong className="metric-value">—</strong>
                <p>No folders have been shared</p>
              </article>
            </section>

            <section className="lower-grid">
              <article className="panel setup-panel">
                <div className="panel-heading">
                  <div>
                    <div className="eyebrow">GETTING STARTED</div>
                    <h2>Build your cluster in a few steps</h2>
                  </div>
                  <span className="step-count">{clusterState?.configured ? "1 of 4" : "0 of 4"}</span>
                </div>
                <div className="setup-list">
                  <div className="setup-step">
                    <span className="step-number">1</span>
                    <div><strong>{clusterState?.configured ? "Cluster created" : "Choose how to get started"}</strong><p>{clusterState?.configured ? clusterState.cluster?.name : "Create a new cluster or join one that already exists."}</p></div>
                    {!clusterState?.configured && <span className="step-state">UP NEXT</span>}
                  </div>
                  <div className="setup-step setup-step--pending">
                    <span className="step-number">2</span>
                    <div><strong>Connect your computers</strong><p>Approve each computer before it can join.</p></div>
                  </div>
                  <div className="setup-step setup-step--pending">
                    <span className="step-number">3</span>
                    <div><strong>Choose what each computer can share</strong><p>Keep control of CPU, memory, and folders.</p></div>
                  </div>
                  <div className="setup-step setup-step--pending">
                    <span className="step-number">4</span>
                    <div><strong>Review and start your cluster</strong><p>Check the settings before anything becomes active.</p></div>
                  </div>
                </div>
              </article>

              <article className="panel service-panel">
                <div className="panel-heading">
                  <div>
                    <div className="eyebrow">COMPUTER STATUS</div>
                    <h2>Ready when you are</h2>
                  </div>
                  <span className="status-pill"><StatusDot tone={agentState === "connected" ? "success" : "warning"} /> {agentState === "connected" ? "CONNECTED" : agentState === "checking" ? "CHECKING" : "NOT CONNECTED"}</span>
                </div>
                <div className="service-status">
                  <div className="service-icon">◉</div>
                  <div>
                    <strong>{agentState === "connected" ? agentHost?.hostname : "HomeCluster agent"}</strong>
                    <p>{agentState === "connected" ? <>{agentHost?.operating_system} · {agentHost?.architecture} · {agentHost?.logical_processors} logical processors · Agent {agentVersion}</> : agentState === "checking" ? "Checking the local agent using the native desktop connection…" : "HomeCluster starts its bundled background service automatically. Retry the connection if your computer is still starting."}</p>
                  </div>
                </div>
                <div className="service-actions"><button className="button button--secondary service-check-button" onClick={() => void checkAgent()} disabled={agentState === "checking"}>{agentState === "checking" ? "Checking…" : "Start / retry service"}</button></div>
                {agentError && <p className="agent-error" role="status">{agentError}</p>}
                <div className="startup-setting">
                  <label className="startup-setting-label" htmlFor="autostart-toggle">
                    <input id="autostart-toggle" className="startup-setting-input" type="checkbox" checked={autostartEnabled} disabled={autostartLoading} onChange={(event) => void updateAutostart(event.target.checked)} />
                    <span className="startup-setting-copy">
                      <strong>Start HomeCluster when I sign in</strong>
                      <small>{autostartLoading ? "Checking this computer…" : autostartEnabled ? "Enabled on this computer." : "Off by default. Turn on to reconnect after sign-in."}</small>
                    </span>
                  </label>
                  {autostartError && <p className="startup-setting-error" role="status">{autostartError}</p>}
                </div>
                <div className="service-footnote">
                  <span className="info-icon">i</span>
                  {clusterState?.configured ? "Cluster identity and signing key are saved locally. Other computers still need to pair." : agentState === "connected" ? "This computer inventory is real. Create a cluster to save this computer as its first node." : "No computer has been added and no hardware metrics are being simulated."}
                </div>
              </article>
            </section>

            <footer className="page-footer">
              <span>HomeCluster is currently in its foundation stage.</span>
              <span>Designed for your private LAN</span>
            </footer>
          </div>
        )}

        {screen === "resources" && (
          <div className="page-content flow-content resources-content">
            <button className="back-link" onClick={goHome}>← Back to overview</button>
            <div className="flow-header">
              <div className="eyebrow">LIVE COMPUTER MONITORING</div>
              <h1>Resources on this computer.</h1>
              <p>These are measurements from this computer only. They are not combined with other computers in your cluster.</p>
            </div>

            <section className="panel controller-backup-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">CONTROLLER RECOVERY</div><h2>Encrypted cluster backup</h2></div>
                <span className="step-count">{clusterState?.configured ? "Controller configured" : "Fresh computer"}</span>
              </div>
              <p>Protect the controller signing key, cluster identity, approved-device records, compute permissions, workload queue and training-run state in one password-encrypted file.</p>
              <label className="workload-form-field" htmlFor="controller-backup-password">
                <span>Backup password</span>
                <input id="controller-backup-password" className="workload-input" type="password" autoComplete="new-password" value={controllerBackupPassphrase} maxLength={1024} onChange={(event) => setControllerBackupPassphrase(event.target.value)} placeholder="At least 12 printable ASCII characters" />
                <small>Use the same password during restore. Store it separately from the .hcbak file.</small>
              </label>
              <div className="workload-action-row">
                <button className="button button--primary" disabled={controllerBackupBusy || agentState !== "connected" || !clusterState?.configured || controllerBackupPassphrase.length < 12} onClick={() => void exportControllerBackup()}>{controllerBackupBusy ? "Working…" : "Export encrypted backup"}</button>
                <button className="button button--secondary" disabled={controllerBackupBusy || agentState !== "connected" || clusterState?.configured || resourceSharingIsMember || controllerBackupPassphrase.length < 12} onClick={() => void restoreControllerBackup()}>{controllerBackupBusy ? "Working…" : "Restore from backup"}</button>
              </div>
              {controllerBackupError && <div className="pairing-error" role="alert">{controllerBackupError}</div>}
              {controllerBackupMessage && <div className="resource-inline-success" role="status">{controllerBackupMessage}</div>}
              <small>Restore is permitted only on a clean computer and never overwrites an existing cluster. Dataset, model and checkpoint files remain separate content-addressed artifacts; re-sync them from an approved member after recovery.</small>
            </section>

            <div className="resource-toolbar">
              <div>
                <strong>{agentHost?.hostname ?? "This computer"}</strong>
                <span>{agentHost?.operating_system ?? "Local device"} · Updates every 5 seconds</span>
              </div>
              <button className="button button--secondary" onClick={() => void refreshResources()} disabled={resourceLoading || agentState !== "connected"}>{resourceLoading ? "Refreshing…" : "Refresh now"}</button>
            </div>
            {resourceError && <div className="pairing-error" role="alert">{resourceError}</div>}
            {resourceSharingIsMember && (
              <section className="panel resource-sharing-panel">
                <label className="resource-sharing-label" htmlFor="share-resource-telemetry">
                  <input
                    id="share-resource-telemetry"
                    type="checkbox"
                    checked={resourceSharingEnabled}
                    disabled={resourceSharingLoading}
                    onChange={(event) => void updateResourceSharing(event.target.checked)}
                  />
                  <span>
                    <strong>Share this computer’s resource readings with the cluster owner</strong>
                    <small>{resourceSharingLoading ? "Updating this computer’s setting…" : resourceSharingEnabled ? "Enabled. Fresh resource readings are sent every 30 seconds over the encrypted member connection." : "Off by default. Nothing is sent until you turn this on."}</small>
                  </span>
                </label>
                <p>Only CPU, memory, system-disk and supported network counters are shared. This does not allow remote control or access to your files.</p>
                <div className="resource-sharing-actions">
                  <button className="button button--secondary device-action-button" disabled={leavingCluster || resourceSharingLoading} onClick={() => void leaveCluster()}>
                    {leavingCluster ? "Leaving cluster…" : "Leave this cluster"}
                  </button>
                </div>
                {resourceSharingError && <div className="resource-inline-error" role="alert">{resourceSharingError}</div>}
              </section>
            )}
            {resourceSharingError && !resourceSharingIsMember && <div className="pairing-error" role="alert">{resourceSharingError}</div>}

            {computeCapacity && (computeCapacity.is_member || computeCapacity.is_controller) && computePolicy && (
              <section className="panel compute-policy-panel">
                <div className="panel-heading">
                  <div><div className="eyebrow">COMPUTE CONTRIBUTION</div><h2>{computeCapacity.is_controller ? "Use the controller computer as a worker" : "Share this computer's processing power"}</h2></div>
                  <span className={computePolicy.enabled ? "member-status member-status--active" : "member-status"}>{computePolicy.enabled ? "ENABLED" : "PAUSED"}</span>
                </div>
                <label className="resource-sharing-label" htmlFor="compute-sharing-enabled">
                  <input
                    id="compute-sharing-enabled"
                    type="checkbox"
                    checked={computePolicy.enabled}
                    disabled={computeSaving}
                    onChange={(event) => setComputePolicy({ ...computePolicy, enabled: event.target.checked })}
                  />
                  <span><strong>Allow HomeCluster to run approved compute tasks on this computer</strong><small>{computeCapacity.is_controller ? "This enables the controller host to process its own queued work. Off by default; a running shard may finish first when paused." : "Off by default. Turning it off stops new work; a running short shard may finish first. This does not enable file or desktop access."}</small></span>
                </label>
                <div className="compute-policy-fields">
                  <label className="compute-policy-field" htmlFor="compute-cpu-workers">
                    <span>CPU workers</span>
                    <input id="compute-cpu-workers" className="workload-input" type="number" min={1} max={Math.max(1, computeCapacity.logical_processors)} value={computeCpuWorkers} onChange={(event) => setComputeCpuWorkers(Math.min(Math.max(1, computeCapacity.logical_processors), Math.max(1, Number(event.target.value) || 1)))} />
                    <small>Up to {computeCapacity.logical_processors} logical processors on this computer.</small>
                  </label>
                  <label className="compute-policy-field" htmlFor="compute-memory-budget">
                    <span>Memory budget (MB)</span>
                    <input id="compute-memory-budget" className="workload-input" type="number" min={64} max={Math.max(64, Math.floor(computeCapacity.available_memory_bytes * 0.8 / 1048576))} step={64} value={computeMemoryMB} onChange={(event) => setComputeMemoryMB(Math.max(64, Number(event.target.value) || 64))} />
                    <small>{formatBytes(computeCapacity.available_memory_bytes)} RAM currently available. Maximum setting is 80% of this reading.</small>
                  </label>
                </div>
                <p className="resource-note">{computeCapacity.hard_resource_limits_available ? `Each workload runs in an OS-isolated process using ${computeCapacity.resource_limit_backend} for the selected CPU quota and memory ceiling. If the OS cannot apply either limit, that task will not run.` : `Hard CPU/RAM enforcement is unavailable, so this computer will not claim compute tasks. ${computeCapacity.resource_limit_note}`}</p>
                {computeError && <div className="resource-inline-error" role="alert">{computeError}</div>}
                <button className="button button--primary" disabled={computeSaving || computeCapacity.logical_processors < 1} onClick={() => void saveComputePolicy()}>{computeSaving ? "Saving settings…" : "Save compute settings"}</button>
              </section>
            )}
            {!resourceSnapshot ? (
              <section className="panel resource-empty">
                <strong>{resourceLoading ? "Reading real hardware measurements…" : "Resource information is not available yet"}</strong>
                <p>{resourceLoading ? "CPU usage is sampled briefly; memory and disk details are read from the operating system." : "Check the local agent connection and refresh this screen."}</p>
              </section>
            ) : (
              <>
                <div className="resource-metric-grid">
                  <article className="panel resource-stat">
                    <div className="metric-card-top"><span>CPU UTILIZATION</span><span className="metric-icon metric-icon--blue">⌁</span></div>
                    <strong>{formatPercent(resourceSnapshot.cpu.utilization_percent)}</strong>
                    <p>{resourceSnapshot.cpu.logical_processors} logical processors · sampled over 200 ms</p>
                  </article>
                  <article className="panel resource-stat">
                    <div className="metric-card-top"><span>MEMORY IN USE</span><span className="metric-icon metric-icon--violet">▦</span></div>
                    <strong>{formatPercent(resourceSnapshot.memory.used_percent)}</strong>
                    <p>{formatBytes(resourceSnapshot.memory.used_bytes)} used of {formatBytes(resourceSnapshot.memory.total_bytes)}</p>
                    <small>{formatBytes(resourceSnapshot.memory.available_bytes)} available</small>
                  </article>
                  <article className="panel resource-stat">
                    <div className="metric-card-top"><span>SYSTEM DISK</span><span className="metric-icon metric-icon--teal">▤</span></div>
                    <strong>{resourceSnapshot.disks.length > 0 ? formatPercent(resourceSnapshot.disks[0].used_percent) : "Unavailable"}</strong>
                    <p>{resourceSnapshot.disks.length > 0 ? `${formatBytes(resourceSnapshot.disks[0].available_bytes)} available` : "No supported volume was reported"}</p>
                  </article>
                </div>
                <section className="panel resource-gpu-panel">
                  <div className="panel-heading">
                    <div><div className="eyebrow">GRAPHICS HARDWARE</div><h2>Detected GPUs</h2></div>
                    <span className="step-count">{resourceSnapshot.gpus?.length ?? 0} detected</span>
                  </div>
                  {(resourceSnapshot.gpus ?? []).length === 0 ? (
                    <p className="member-empty">No graphics adapter details were reported by this computer. Detection depends on the operating-system hardware inventory tools.</p>
                  ) : (
                    <div className="resource-list">
                      {(resourceSnapshot.gpus ?? []).map((gpu, index) => (
                        <div className="resource-list-row" key={gpu.bus_id || gpu.device_id || `${gpu.vendor}-${gpu.name}-${index}`}>
                          <div className="resource-list-copy">
                            <strong>{gpu.name}</strong>
                            <span>{gpu.vendor}{gpu.device_id ? ` · ${gpu.device_id}` : ""}{gpu.driver ? ` · ${gpu.driver}` : ""}</span>
                          </div>
                          <div className="resource-list-value">
                            <strong>{gpu.vram_total_bytes ? (gpu.vram_used_bytes != null ? `${formatBytes(gpu.vram_used_bytes)} / ${formatBytes(gpu.vram_total_bytes)} VRAM used` : `${formatBytes(gpu.vram_total_bytes)} VRAM`) : "VRAM unavailable"}</strong>
                            <span>{gpu.driver_version ? `Driver ${gpu.driver_version}` : "Driver version unavailable"}</span>
                            {(gpu.utilization_percent != null || gpu.temperature_celsius != null) && (
                              <span>{gpu.utilization_percent != null ? `${formatPercent(gpu.utilization_percent)} GPU` : "GPU utilization unavailable"}{gpu.temperature_celsius != null ? ` · ${gpu.temperature_celsius}°C` : ""}</span>
                            )}
                          </div>
                        </div>
                      ))}
                    </div>
                  )}
                  <p className="resource-note">GPU work is not scheduled yet. NVIDIA utilization, temperature and VRAM use appear when a compatible nvidia-smi driver reports them; other adapters may show hardware details only.</p>
                </section>
                <div className="resource-detail-grid">
                  <section className="panel resource-detail-panel">
                    <div className="panel-heading">
                      <div><div className="eyebrow">LOCAL STORAGE</div><h2>System volumes</h2></div>
                      <span className="step-count">{resourceSnapshot.disks.length} reported</span>
                    </div>
                    {resourceSnapshot.disks.length === 0 ? <p className="member-empty">Disk usage is not available on this computer.</p> : (
                      <div className="resource-list">
                        {resourceSnapshot.disks.map((disk) => (
                          <div className="resource-list-row" key={disk.mount_point}>
                            <div className="resource-list-copy">
                              <strong>{disk.name}</strong>
                              <span>{disk.mount_point}{disk.filesystem ? ` · ${disk.filesystem}` : ""}</span>
                            </div>
                            <div className="resource-list-value">
                              <strong>{formatPercent(disk.used_percent)} used</strong>
                              <span>{formatBytes(disk.available_bytes)} available of {formatBytes(disk.total_bytes)}</span>
                            </div>
                          </div>
                        ))}
                      </div>
                    )}
                  </section>
                  <section className="panel resource-detail-panel">
                    <div className="panel-heading">
                      <div><div className="eyebrow">NETWORK ACTIVITY</div><h2>Data counters</h2></div>
                      <span className="step-count">{resourceSnapshot.network?.available ? `${resourceSnapshot.network.interface_count} interfaces` : "Unavailable"}</span>
                    </div>
                    {resourceSnapshot.network?.available ? (
                      <div className="resource-network-grid">
                        <div><span>Received since boot</span><strong>{formatBytes(resourceSnapshot.network.received_bytes)}</strong></div>
                        <div><span>Sent since boot</span><strong>{formatBytes(resourceSnapshot.network.sent_bytes)}</strong></div>
                      </div>
                    ) : (
                      <p className="member-empty">Network byte counters are not supported by this computer's current collector.</p>
                    )}
                    <p className="resource-note">These are cumulative operating-system counters, not live transfer speeds.</p>
                  </section>
                </div>
                {resourceSnapshot.warnings.length > 0 && (
                  <section className="panel resource-warning-panel">
                    <strong>Some measurements are unavailable</strong>
                    {resourceSnapshot.warnings.map((warning) => <p key={warning}>{warning}</p>)}
                  </section>
                )}
                <p className="resource-updated">Last updated {new Date(resourceSnapshot.collected_at_utc).toLocaleTimeString()}</p>
              </>
            )}
            {clusterState?.configured && (
              <section className="panel resource-members-panel">
                <div className="panel-heading">
                  <div><div className="eyebrow">CLUSTER MEMBER REPORTS</div><h2>Resources shared by other computers</h2></div>
                  <span className="step-count">{reportingMembers.length} reporting</span>
                </div>
                <p className="resource-members-intro">Each joined computer chooses whether to share. These readings stay separate and are not added together or pooled.</p>
                {reportingMembers.length === 0 ? (
                  <p className="member-empty">No approved member is sharing resource readings yet. Enable resource sharing from the Resources screen on each joining computer.</p>
                ) : (
                  <div className="resource-member-list">
                    {reportingMembers.map((device) => {
                      const report = device.resource_snapshot!;
                      const reportTime = new Date(report.collected_at_utc);
                      const isStale = !Number.isFinite(reportTime.getTime()) || Date.now() - reportTime.getTime() > 90_000;
                      return (
                        <div className="resource-member-row" key={device.device_id}>
                          <div className="resource-member-heading">
                            <div>
                              <strong>{device.device_name || device.device_id}</strong>
                              <span>{device.online ? "Online" : "Offline"} · {isStale ? "Last report is stale" : `Updated ${reportTime.toLocaleTimeString()}`}</span>
                            </div>
                            <span className={isStale ? "member-status" : "member-status member-status--active"}>{isStale ? "STALE" : "REPORTING"}</span>
                          </div>
                          <div className="resource-member-metrics">
                            <span>CPU <strong>{formatPercent(report.cpu.utilization_percent)}</strong></span>
                            <span>RAM <strong>{formatPercent(report.memory.used_percent)}</strong></span>
                            <span>System disk <strong>{report.disks.length ? formatPercent(report.disks[0].used_percent) : "Unavailable"}</strong></span>
                            <span>Memory <strong>{formatBytes(report.memory.used_bytes)} / {formatBytes(report.memory.total_bytes)}</strong></span>
                            <span>GPU <strong>{report.gpus?.length ? report.gpus.map((gpu) => `${gpu.name}${gpu.vram_total_bytes ? ` · ${formatBytes(gpu.vram_total_bytes)}` : ""}`).join(", ") : "Not detected"}</strong></span>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </section>
            )}
          </div>
        )}


        {screen === "storage" && (
          <div className="page-content flow-content workloads-content">
            <button className="back-link" onClick={goHome}>← Back to overview</button>
            <div className="flow-header">
              <div className="eyebrow">DATASETS · MODELS · CHECKPOINTS</div>
              <h1>Cluster artifacts.</h1>
              <p>Import training files on this computer, verify them in small chunks, and share or retrieve them through your paired controller.</p>
            </div>

            <section className="panel artifact-import-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">LOCAL FILE IMPORT</div><h2>Add a dataset or model file</h2></div>
                <span className="step-count">Up to 1 GiB per file</span>
              </div>
              <div className="workload-form-grid">
                <label className="workload-form-field" htmlFor="artifact-kind">
                  <span>File type</span>
                  <select id="artifact-kind" className="workload-input" value={artifactKind} onChange={(event) => setArtifactKind(event.target.value as ArtifactKind)}>
                    <option value="dataset">Dataset</option>
                    <option value="model">Model weights</option>
                    <option value="checkpoint">Training checkpoint</option>
                  </select>
                  <small>Used for organization only. It does not execute the selected file.</small>
                </label>
                <label className="workload-form-field" htmlFor="artifact-visibility">
                  <span>Who can read it?</span>
                  <select id="artifact-visibility" className="workload-input" value={artifactVisibility} onChange={(event) => setArtifactVisibility(event.target.value as ArtifactVisibility)}>
                    <option value="cluster">Approved cluster members</option>
                    <option value="private">Only this computer</option>
                  </select>
                  <small>Private artifacts stay local until you choose to share a copy.</small>
                </label>
              </div>
              <div className="workload-action-row">
                <button className="button button--primary" disabled={artifactBusy} onClick={() => void stageArtifact()}>{artifactBusy ? "Importing…" : "Choose file and import"}</button>
                <button className="button button--secondary" disabled={artifactLoading || artifactBusy} onClick={() => void refreshArtifacts()}>{artifactLoading ? "Refreshing…" : "Refresh local files"}</button>
              </div>
              {artifactProgress && (
                <div className="artifact-progress" role="status">
                  <div><strong>{artifactProgress.phase === "complete" ? "File verified" : "Verifying and importing file"}</strong><span>{artifactProgress.uploaded_chunks.toLocaleString()} / {artifactProgress.total_chunks.toLocaleString()} chunks</span></div>
                  <progress max={artifactProgress.total_chunks || 1} value={artifactProgress.uploaded_chunks} />
                </div>
              )}
              <p className="resource-note">Files are hashed twice and uploaded one 1 MiB chunk at a time. HomeCluster rejects changed or damaged chunks. The current per-file limit is 1 GiB and the local artifact store is limited to 2 GiB.</p>
            </section>

            {artifactError && <div className="pairing-error" role="alert">{artifactError}</div>}

            <section className="panel artifact-list-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">THIS COMPUTER</div><h2>Local artifacts</h2></div>
                <span className="step-count">{artifacts.length} files</span>
              </div>
              {artifacts.length === 0 ? (
                <p className="member-empty">{artifactLoading ? "Loading local artifacts…" : "No files imported yet. Choose a dataset, model file or checkpoint to start."}</p>
              ) : (
                <div className="artifact-list">
                  {artifacts.map((artifact) => (
                    <article className="artifact-row" key={artifact.sha256}>
                      <div className="artifact-heading">
                        <div className="artifact-file-icon">▤</div>
                        <div className="artifact-title">
                          <strong>{artifact.name}</strong>
                          <span>{artifact.kind.toUpperCase()} · {formatBytes(artifact.size_bytes)} · {artifact.visibility === "cluster" ? "Cluster-visible" : "Private"}</span>
                        </div>
                        <span className={artifact.complete ? "member-status member-status--active" : "member-status"}>{artifact.complete ? "VERIFIED" : "INCOMPLETE"}</span>
                      </div>
                      <code className="artifact-digest">{artifact.sha256}</code>
                      <div className="artifact-meta">
                        <span>Added {new Date(artifact.created_at_utc).toLocaleString()}</span>
                        <span>{artifact.chunk_sha256.length.toLocaleString()} chunks</span>
                      </div>
                      <div className="workload-action-row artifact-actions">
                        {!clusterState?.configured && (
                          <button className="button button--secondary device-action-button" disabled={artifactBusy || !artifact.complete} onClick={() => void publishArtifact(artifact.sha256)}>Publish to controller</button>
                        )}
                        <button className="button button--secondary device-action-button" disabled={artifactBusy} onClick={() => void removeArtifact(artifact.sha256)}>Delete local copy</button>
                      </div>
                    </article>
                  ))}
                </div>
              )}
            </section>

            {resourceSharingIsMember && (
              <section className="panel artifact-list-panel">
                <div className="panel-heading">
                  <div><div className="eyebrow">PAIRED CONTROLLER</div><h2>Available cluster artifacts</h2></div>
                  <button className="button button--secondary device-action-button" disabled={remoteArtifactLoading || artifactBusy} onClick={() => void refreshRemoteArtifacts()}>{remoteArtifactLoading ? "Checking…" : "Refresh catalog"}</button>
                </div>
                {remoteArtifacts.length === 0 ? (
                  <p className="member-empty">{remoteArtifactLoading ? "Checking the controller…" : "No shared files are currently available, or the controller is offline."}</p>
                ) : (
                  <div className="artifact-list">
                    {remoteArtifacts.map((artifact) => (
                      <article className="artifact-row" key={artifact.sha256}>
                        <div className="artifact-heading">
                          <div className="artifact-file-icon">⇩</div>
                          <div className="artifact-title">
                            <strong>{artifact.name}</strong>
                            <span>{artifact.kind.toUpperCase()} · {formatBytes(artifact.size_bytes)} · {artifact.visibility === "cluster" ? "Shared with cluster" : "Private to uploader"}</span>
                          </div>
                          <span className="member-status member-status--active">VERIFIED</span>
                        </div>
                        <code className="artifact-digest">{artifact.sha256}</code>
                        <div className="artifact-meta"><span>Uploaded {new Date(artifact.created_at_utc).toLocaleString()}</span><span>{artifact.chunk_sha256.length.toLocaleString()} chunks</span></div>
                        <div className="workload-action-row artifact-actions">
                          <button className="button button--primary device-action-button" disabled={artifactBusy || artifacts.some((local) => local.sha256 === artifact.sha256 && local.complete)} onClick={() => void syncArtifact(artifact.sha256)}>{artifacts.some((local) => local.sha256 === artifact.sha256 && local.complete) ? "Already on this computer" : "Download and verify"}</button>
                        </div>
                      </article>
                    ))}
                  </div>
                )}
                <p className="resource-note">Only cluster-visible artifacts and this computer's own private uploads are listed. Each download is rechecked against the per-chunk and whole-file SHA-256 digests before becoming available locally.</p>
              </section>
            )}
          </div>
        )}

        {screen === "workloads" && (
          <div className="page-content flow-content workloads-content">
            <button className="back-link" onClick={goHome}>← Back to overview</button>
            <div className="flow-header">
              <div className="eyebrow">DISTRIBUTED CPU WORKLOADS</div>
              <h1>Cluster workloads.</h1>
              <p>Queue a matrix benchmark. HomeCluster splits it into row ranges so multiple opted-in computers can calculate different parts at the same time over the encrypted cluster connection.</p>
            </div>
            <section className="panel training-runtime-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">LOCAL FRAMEWORK DETECTION</div><h2>Training runtime readiness</h2></div>
                <button className="button button--secondary device-action-button" disabled={trainingRuntimeLoading || agentState !== "connected"} onClick={() => void refreshTrainingRuntime()}>{trainingRuntimeLoading ? "Checking…" : "Recheck runtime"}</button>
              </div>
              {trainingRuntimeError && <p className="resource-inline-error">{trainingRuntimeError}</p>}
              {trainingRuntimeLoading && !trainingRuntime ? (
                <p className="member-empty">Checking installed Python and machine-learning libraries…</p>
              ) : trainingRuntime ? (
                <>
                  <div className="training-runtime-grid">
                    <div><span>Python 3</span><strong>{trainingRuntime.python_version || "Not detected"}</strong></div>
                    <div><span>PyTorch</span><strong>{trainingRuntime.pytorch_version || "Not detected"}</strong></div>
                    <div><span>CPU distributed</span><strong>{trainingRuntime.cpu_training === "available" ? "Gloo available" : trainingRuntime.cpu_training === "experimental" ? "Experimental" : "Not ready"}</strong></div>
                    <div><span>GPU runtime</span><strong>{trainingRuntime.cuda_available ? (trainingRuntime.rocm_version ? "ROCm" : "CUDA") : trainingRuntime.directml_available ? "DirectML (local)" : "Not ready"}</strong></div>
                    <div><span>GPU execution</span><strong>{trainingRuntime.gpu_execution_tested ? (trainingRuntime.gpu_execution_backend || "GPU").toUpperCase() + " verified locally" : trainingRuntime.gpu_training === "detected-unverified" ? "Detected · test failed" : "Not qualified"}</strong></div>
                  </div>
                  {trainingRuntime.devices && trainingRuntime.devices.length > 0 && (
                    <div className="training-device-list">
                      {trainingRuntime.devices.map((device, index) => (
                        <div key={device.name + index}>
                          <strong>{device.name}</strong>
                          <span>{device.backend.toUpperCase()}{device.memory_bytes ? " · " + formatBytes(device.memory_bytes) : ""} · {device.execution_tested ? "forward/backward passed" : "not verified"}</span>
                        </div>
                      ))}
                    </div>
                  )}
                  {trainingRuntime.notes && trainingRuntime.notes.length > 0 && (
                    <ul className="training-runtime-notes">
                      {trainingRuntime.notes.map((note, index) => <li key={index}>{note}</li>)}
                    </ul>
                  )}
                  <p className="resource-note">The GPU execution check runs a tiny fixed forward/backward operation only. It does not prove distributed GPU compatibility or create a training model. HomeCluster training communication will use authenticated encrypted transport, not exposed PyTorch peer ports.</p>
                </>
              ) : (
                <p className="member-empty">Training runtime has not been checked yet.</p>
              )}
            </section>
            <section className="panel training-benchmark-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">LOCAL TRANSFORMER QUALIFICATION</div><h2>Test CPU / GPU training speed</h2></div>
                <button className="button button--primary device-action-button" disabled={trainingBenchmarkLoading || agentState !== "connected"} onClick={() => void runTransformerBenchmark()}>{trainingBenchmarkLoading ? "Testing…" : "Run 3-step test"}</button>
              </div>
              <div className="training-benchmark-controls">
                <label htmlFor="training-benchmark-backend">Use device</label>
                <select id="training-benchmark-backend" value={trainingBenchmarkBackend} disabled={trainingBenchmarkLoading} onChange={(event) => setTrainingBenchmarkBackend(event.target.value as "auto" | "cpu" | "gpu")}>
                  <option value="auto">Automatic (GPU if supported, otherwise CPU)</option>
                  <option value="cpu">CPU only</option>
                  <option value="gpu">GPU only (fail if not ready)</option>
                </select>
              </div>
              {trainingBenchmarkError && <p className="resource-inline-error">{trainingBenchmarkError}</p>}
              {trainingBenchmarkLoading && <p className="member-empty">Running a small synthetic Transformer forward/backward benchmark locally…</p>}
              {trainingBenchmark && (
                <div className="training-benchmark-result">
                  <div className="training-runtime-grid">
                    <div><span>Result</span><strong>{trainingBenchmark.status.toUpperCase()}</strong></div>
                    <div><span>Backend</span><strong>{trainingBenchmark.backend ? trainingBenchmark.backend.toUpperCase() : "Unavailable"}</strong></div>
                    <div><span>Steps / second</span><strong>{typeof trainingBenchmark.steps_per_second === "number" ? trainingBenchmark.steps_per_second.toFixed(2) : "—"}</strong></div>
                    <div><span>Tokens / second</span><strong>{typeof trainingBenchmark.tokens_per_second === "number" ? Math.round(trainingBenchmark.tokens_per_second).toLocaleString() : "—"}</strong></div>
                    <div><span>Time per step</span><strong>{typeof trainingBenchmark.milliseconds_per_step === "number" ? trainingBenchmark.milliseconds_per_step.toFixed(1) + " ms" : "—"}</strong></div>
                    <div><span>Final loss</span><strong>{typeof trainingBenchmark.final_loss === "number" ? trainingBenchmark.final_loss.toFixed(4) : "—"}</strong></div>
                    <div><span>Parameters</span><strong>{typeof trainingBenchmark.parameter_count === "number" ? trainingBenchmark.parameter_count.toLocaleString() : "—"}</strong></div>
                    <div><span>Peak GPU memory</span><strong>{trainingBenchmark.peak_memory_bytes ? formatBytes(trainingBenchmark.peak_memory_bytes) : "Not reported"}</strong></div>
                  </div>
                  {trainingBenchmark.device_name && <small className="training-benchmark-device">{trainingBenchmark.device_name} · PyTorch {trainingBenchmark.pytorch_version || "version unavailable"} · {trainingBenchmark.elapsed_millis || 0} ms total</small>}
                  {trainingBenchmark.note && <p className="resource-note">{trainingBenchmark.note}</p>}
                </div>
              )}
              <p className="resource-note">This is a fixed 2-layer, 32-wide Transformer test using generated sample tokens. It does not read your dataset, upload information, save a model, or distribute training across computers. It measures whether this one computer can run the selected local backend.</p>
            </section>
            <section className="panel workload-queue-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">PERSISTENT TRAINING RUNS</div><h2>Model training progress</h2><small>{onlineTrainingWorkers} online opted-in compute device{onlineTrainingWorkers === 1 ? "" : "s"} detected</small></div>
                <button className="button button--secondary device-action-button" disabled={workloadBusy} onClick={() => void refreshTrainingRuns()}>Refresh runs</button>
              </div>
              {trainingRunsError && <p className="resource-inline-error">{trainingRunsError}</p>}
              {trainingRuns.length === 0 ? (
                <p className="member-empty">No training runs yet. Start a run below.</p>
              ) : (
                <div className="workload-task-list">
                  {trainingRuns.map((run) => (
                    <article className="workload-task-row" key={run.run_id}>
                      <div className="workload-task-main">
                        <strong>{run.run_id}</strong>
                        <span>{run.paused && run.status === "running" ? "PAUSING" : run.status.toUpperCase()} · {run.completed_steps}{run.target_steps > 0 ? ` / ${run.target_steps} target steps` : " committed steps"} · next step {run.next_step} · {run.world_size} worker shards</span>
                        <small>Model {run.model_sha256.slice(0, 16)}… · Updated {new Date(run.updated_at_utc).toLocaleString()}</small>
                        {run.checkpoint_sha256 && <small>Verified checkpoint {run.checkpoint_sha256.slice(0, 20)}…</small>}
                        {typeof run.last_loss === "number" && <small>Last loss {run.last_loss.toFixed(5)} · gradient norm {Number(run.last_gradient_norm || 0).toFixed(5)}</small>}
                        {run.last_error && <small className="resource-inline-error">{run.last_error}</small>}
                        {run.target_steps > 0 && run.status !== "completed" && (
                          <div className="workload-action-row">
                            <button className="button button--secondary device-action-button" disabled={workloadBusy} onClick={() => void controlTinyLMTrainingRun(run.run_id, run.status === "failed" || run.paused ? "resume" : "pause")}>{run.status === "failed" ? "Retry failed step" : run.paused ? "Resume training" : "Pause after current step"}</button>
                          </div>
                        )}
                      </div>
                    </article>
                  ))}
                </div>
              )}
            </section>
            <section className="panel workload-create-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">EXPERIMENTAL CPU TRAINING</div><h2>Train tiny byte-level model</h2></div>
                <span className="step-count">Gradient shards</span>
              </div>
              <label className="workload-form-field" htmlFor="training-run-id">
                <span>Training run ID</span>
                <input id="training-run-id" className="workload-input" value={trainingRunId} maxLength={128} onChange={(event) => setTrainingRunId(event.target.value)} />
              </label>
              <label className="workload-form-field" htmlFor="training-text">
                <span>Training text (UTF-8 bytes)</span>
                <textarea id="training-text" className="workload-input" rows={4} value={trainingText} onChange={(event) => setTrainingText(event.target.value.slice(0, 16384))} />
                <small>{trainingByteCount} / 16,384 bytes · {trainingSampleCount} valid byte-pair samples. Separate documents with a blank line; pairs never cross document boundaries. This remains a tiny next-byte reference, not a Transformer.</small>
              </label>
              <label className="workload-form-field" htmlFor="training-world-size">
                <span>Worker shards</span>
                <input id="training-world-size" className="workload-input" type="number" min={1} value={trainingWorldSize} max={maxTrainingWorkers} onChange={(event) => setTrainingWorldSize(Math.max(1, Math.min(maxTrainingWorkers, Number(event.target.value) || 1)))} />
                <small>One gradient rank per online opted-in computer. Each computer keeps its own full model replica; RAM is not pooled.</small>
              </label>
              <label className="workload-form-field" htmlFor="training-target-steps">
                <span>Automatic training target (global steps)</span>
                <input id="training-target-steps" className="workload-input" type="number" min={1} max={10000} value={trainingTargetSteps} onChange={(event) => setTrainingTargetSteps(Math.min(10000, Math.max(1, Number(event.target.value) || 1)))} />
                <small>HomeCluster queues the next step only after the previous distributed step is verified and checkpointed. Maximum 10,000 steps per run.</small>
              </label>
              <label className="workload-form-field" htmlFor="training-checkpoint-sha">
                <span>Restore checkpoint SHA-256</span>
                <input id="training-checkpoint-sha" className="workload-input" value={trainingCheckpointSha} maxLength={64} spellCheck={false} autoCapitalize="off" onChange={(event) => setTrainingCheckpointSha(event.target.value.trim().toLowerCase())} placeholder="Paste the full 64-character checkpoint digest" />
                <small>Use the full digest shown in Artifacts and provide the exact original training text above. Restore is only available when this run record is missing.</small>
              </label>
              <div className="workload-action-row">
                <button className="button button--primary" disabled={workloadBusy || trainingByteCount < 2 || trainingByteCount > 16384 || !trainingRunId.trim() || trainingRunIdBytes > 128 || onlineTrainingWorkers < 1 || trainingWorldSize > onlineTrainingWorkers || trainingWorldSize > trainingSampleCount} onClick={() => void createTinyLMTrainingStep()}>{workloadBusy ? "Submitting…" : "Queue one step"}</button>
                <button className="button button--primary" disabled={workloadBusy || trainingByteCount < 2 || trainingByteCount > 16384 || !trainingRunId.trim() || trainingRunIdBytes > 128 || onlineTrainingWorkers < 1 || trainingWorldSize > onlineTrainingWorkers || trainingWorldSize > trainingSampleCount || trainingTargetSteps < 1 || trainingTargetSteps > 10000} onClick={() => void startTinyLMTrainingRun()}>{workloadBusy ? "Starting…" : "Start automatic training"}</button>
                <button className="button button--secondary" disabled={workloadBusy || !trainingRunId.trim() || trainingRunIdBytes > 128 || trainingByteCount < 2 || trainingByteCount > 16384 || !trainingCheckpointShaValid} onClick={() => void restoreTinyLMTrainingRun()}>{workloadBusy ? "Working…" : "Restore checkpoint"}</button>
              </div>
              <p className="resource-note">Experimental CPU-only byte-level bigram reference. Automatic runs queue one distributed step at a time, verify all gradients, and checkpoint every committed step. Pause takes effect at the next committed boundary. This is not a Transformer, GPU trainer or production LLM.</p>
            </section>
            <section className="panel workload-create-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">SAFE TEST WORKLOAD</div><h2>Run a matrix benchmark</h2></div>
                <span className="step-count">Distributed CPU prototype</span>
              </div>
              <div className="workload-form-grid">
                <label className="workload-form-field" htmlFor="matrix-size">
                  <span>Matrix size</span>
                  <input id="matrix-size" className="workload-input" type="number" min={8} max={128} step={8} value={matrixSize} onChange={(event) => setMatrixSize(Math.min(128, Math.max(8, Number(event.target.value) || 8)))} />
                  <small>Between 8 and 128. Larger matrices take longer.</small>
                </label>
                <label className="workload-form-field" htmlFor="matrix-seed">
                  <span>Deterministic seed</span>
                  <input id="matrix-seed" className="workload-input" type="number" min={-1000000000} max={1000000000} value={matrixSeed} onChange={(event) => setMatrixSeed(Math.max(-1000000000, Math.min(1000000000, Number(event.target.value) || 0)))} />
                  <small>Same size and seed produce the same verification hash.</small>
                </label>
              </div>
              <div className="workload-action-row">
                <button className="button button--primary" disabled={workloadBusy || matrixSize < 8 || matrixSize > 128} onClick={() => void createMatrixWorkload()}>{workloadBusy ? "Submitting…" : "Add workload to queue"}</button>
                <button className="button button--secondary" disabled={workloadLoading || workloadBusy} onClick={() => void refreshWorkloads()}>{workloadLoading ? "Refreshing…" : "Refresh queue"}</button>
              </div>
              <p className="resource-note">This test uses CPU only. Every row range is an independent task; the controller combines the verified pieces when all ranges finish. It does not train a language model and does not use detected GPUs.</p>
            </section>
            {workloadError && <div className="pairing-error" role="alert">{workloadError}</div>}
            <section className="panel workload-queue-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">DISTRIBUTED MATRIX BATCHES</div><h2>Combined results</h2></div>
                <span className="step-count">{workloadBatches.length} batches</span>
              </div>
              {workloadBatches.length === 0 ? (
                <p className="member-empty">The combined output will appear here after every row shard has been completed and independently verified.</p>
              ) : (
                <div className="workload-task-list">
                  {workloadBatches.map((batch) => (
                    <article className="workload-task-row" key={batch.batch_id}>
                      <div className="workload-task-heading">
                        <div><strong>{batch.size} × {batch.size} matrix · Seed {batch.seed}</strong><span>{batch.completed_shards} of {batch.total_shards} row shards verified</span></div>
                        <span className={batch.status === "completed" ? "member-status member-status--active" : batch.status === "running" ? "member-status member-status--active" : "member-status"}>{batch.status.toUpperCase()}</span>
                      </div>
                      {batch.status === "completed" && batch.aggregate_sha256 && (
                        <div className="workload-result">
                          <strong>Combined matrix output verified</strong>
                          <code>{batch.aggregate_sha256}</code>
                          <span>{batch.operations.toLocaleString()} operations · {batch.total_shards} worker tasks</span>
                        </div>
                      )}
                    </article>
                  ))}
                </div>
              )}
            </section>
            <section className="panel workload-queue-panel">
              <div className="panel-heading">
                <div><div className="eyebrow">PERSISTENT CONTROLLER QUEUE</div><h2>Row-shard tasks</h2></div>
                <span className="step-count">{workloadTasks.length} tasks</span>
              </div>
              {workloadTasks.length === 0 ? (
                <p className="member-empty">{workloadLoading ? "Loading workload queue…" : "No workloads have been queued yet. Add a matrix benchmark to test a joined worker."}</p>
              ) : (
                <div className="workload-task-list">
                  {workloadTasks.map((task) => (
                    <article className="workload-task-row" key={task.id}>
                      <div className="workload-task-heading">
                        <div><strong>{task.kind === "matrix-multiply" ? "Matrix row shard" : task.kind}</strong><span>{task.payload?.size ?? "?"} × {task.payload?.size ?? "?"} · Rows {task.payload?.row_start ?? 0}–{(task.payload?.row_end ?? task.payload?.size ?? 1) - 1} · Attempt {task.attempts}</span></div>
                        <span className={task.status === "completed" ? "member-status member-status--active" : task.status === "running" ? "member-status member-status--active" : "member-status"}>{task.status.replaceAll("_", " ").toUpperCase()}</span>
                      </div>
                      <div className="workload-task-meta">
                        <span>Created {new Date(task.created_at_utc).toLocaleString()}</span>
                        {task.assigned_controller && <span>Worker: this controller computer</span>}
                        {task.assigned_device_id && !task.assigned_controller && <span>Worker {task.assigned_device_id.slice(0, 10)}…</span>}
                      </div>
                      {task.result && <div className="workload-result"><strong>{task.result.verified ? "Output verified" : "Output returned"}</strong><code>{task.result.sha256}</code><span>{task.result.operations.toLocaleString()} operations</span></div>}
                      {task.error && <p className="resource-inline-error">{task.error}</p>}
                      {(task.status === "queued" || task.status === "running" || task.status === "cancel_requested") && (
                        <div className="workload-task-actions">
                          <button className="button button--secondary device-action-button" disabled={workloadBusy} onClick={() => void cancelWorkload(task.id)}>{task.status === "queued" ? "Cancel task" : "Request cancellation"}</button>
                        </div>
                      )}
                    </article>
                  ))}
                </div>
              )}
            </section>
            <p className="resource-note">Each matrix is split into independent row ranges. Multiple opted-in computers can claim different ranges at the same time; the controller verifies every shard and combines the final matrix digest in row order. OS-level hard resource enforcement, GPU scheduling, model checkpoints and distributed LLM training are not part of this prototype.</p>
          </div>
        )}
        {screen === "create" && (
          <div className="page-content flow-content">
            <button className="back-link" onClick={goHome}>← Back to overview</button>
            <div className="flow-header">
              <div className="eyebrow">CREATE A NEW CLUSTER</div>
              <h1>Start with one computer.</h1>
              <p>Choose a name for your private computing network. You can connect other computers after the cluster service is ready.</p>
            </div>
            <div className="flow-card">
              <div className="flow-progress"><span className="flow-progress-active" /><span className={showCreateReview ? "flow-progress-active" : ""} /><span /><span /></div>
              {!showCreateReview ? (
                <>
                  <div className="flow-card-heading">
                    <span className="flow-step-label">STEP 1 OF 4</span>
                    <h2>What would you like to call your cluster?</h2>
                    <p>Use a name that helps you recognise this group of computers.</p>
                  </div>
                  <label className="field-label" htmlFor="cluster-name">Cluster name</label>
                  <input
                    id="cluster-name"
                    className="text-field"
                    value={clusterName}
                    onChange={(event) => setClusterName(event.target.value)}
                    maxLength={32}
                    placeholder="For example, My Home Network"
                    autoComplete="off"
                  />
                  <div className="field-hint">{clusterName.trim().length}/32 characters · You can change this later.</div>
                  <div className="flow-actions">
                    <button className="button button--secondary" onClick={goHome}>Cancel</button>
                    <button className="button button--primary" disabled={clusterName.trim().length < 3} onClick={() => setShowCreateReview(true)}>Continue <span className="button-arrow">→</span></button>
                  </div>
                </>
              ) : (
                <>
                  <div className="flow-card-heading">
                    <span className="flow-step-label">STEP 2 OF 4 · REVIEW</span>
                    <h2>Ready to create this cluster?</h2>
                    <p>The cluster identity and signing key will be created on this computer and saved in your user configuration.</p>
                  </div>
                  <div className="review-row"><span>Cluster name</span><strong>{clusterName.trim()}</strong></div>
                  <div className="review-row"><span>First computer</span><strong>{agentHost?.hostname ?? "Not connected"}</strong></div>
                  <div className="review-row"><span>Network access</span><strong>Private local network</strong></div>
                  {agentState === "connected" ? (
                    <div className="integration-notice integration-notice--ready">
                      <StatusDot tone="success" />
                      <div><strong>Local agent connected</strong><p>HomeCluster can now save the cluster identity and signing key on this computer.</p></div>
                    </div>
                  ) : (
                    <div className="integration-notice">
                      <StatusDot tone="warning" />
                      <div><strong>Start the background service first</strong><p>Return to the overview and select “Start / retry service”. The installer already includes the background agent; Go does not need to be installed separately.</p></div>
                    </div>
                  )}
                  {createError && <p className="agent-error" role="alert">{createError}</p>}
                  <div className="flow-actions">
                    <button className="button button--secondary" onClick={() => setShowCreateReview(false)} disabled={creatingCluster}>Back</button>
                    <button className={agentState === "connected" ? "button button--primary" : "button button--disabled"} disabled={agentState !== "connected" || creatingCluster} onClick={() => void createLocalCluster()}>{creatingCluster ? "Creating…" : "Create cluster"} <span className="button-arrow">→</span></button>
                  </div>
                </>
              )}
            </div>
          </div>
        )}

        {screen === "join" && (
          <div className="page-content flow-content">
            <button className="back-link" onClick={goHome}>← Back to overview</button>
            <div className="flow-header">
              <div className="eyebrow">JOIN AN EXISTING CLUSTER</div>
              <h1>Connect to your network.</h1>
              <p>Paste the one-time invitation shared by the cluster owner. This computer will request access, and the owner must approve it before membership is issued.</p>
            </div>
            <section className="panel nearby-panel">
              <div className="panel-heading">
                <div>
                  <div className="eyebrow">LOCAL NETWORK DISCOVERY</div>
                  <h2>Nearby HomeCluster computers</h2>
                </div>
                <button className="button button--secondary device-action-button" disabled={discovering} onClick={() => void discoverNearby()}>{discovering ? "Scanning…" : "Scan network"}</button>
              </div>
              <p className="device-panel-intro">Discovery finds HomeCluster controllers on this LAN. You still need a valid one-time invitation from the owner before joining.</p>
              {discoveryError && <p className="agent-error" role="alert">{discoveryError}</p>}
              {nearbyCandidates.length === 0 ? (
                <p className="member-empty">{discovering ? "Searching this local network for HomeCluster computers…" : "No HomeCluster controllers were found in the last scan."}</p>
              ) : (
                <div className="nearby-list">
                  {nearbyCandidates.map((candidate) => (
                    <div className="nearby-row" key={candidate.host_name + ":" + candidate.port}>
                      <div className="device-avatar">HC</div>
                      <div className="device-list-copy">
                        <strong>{candidate.instance || candidate.host_name}</strong>
                        <span>{candidate.addresses.join(" · ") || candidate.host_name}:{candidate.port}</span>
                        {candidate.cluster_id && <small>Cluster ID: {candidate.cluster_id}</small>}
                      </div>
                      <span className="member-status member-status--active">DISCOVERED</span>
                    </div>
                  ))}
                </div>
              )}
            </section>
            <div className="flow-card join-flow-card">
              <div className="flow-progress"><span className="flow-progress-active" /><span className={joinResult ? "flow-progress-active" : ""} /><span /><span /></div>
              <div className="flow-card-heading">
                <span className="flow-step-label">DEVICE INVITATION</span>
                <h2>Enter your invitation details</h2>
                <p>Use the complete JSON invitation copied from the cluster owner's HomeCluster screen.</p>
              </div>
              <label className="field-label" htmlFor="invite-code">Invitation JSON</label>
              <textarea
                id="invite-code"
                className="text-field join-invite-field"
                rows={7}
                value={inviteCode}
                onChange={(event) => { setInviteCode(event.target.value); setJoinResult(null); setJoinError(""); }}
                maxLength={16384}
                placeholder={'Paste the complete invitation JSON here\n{ "id": "...", "cluster_id": "...", ... }'}
                spellCheck={false}
                disabled={joining || joinResult?.status === "pending" || joinResult?.status === "joined"}
              />
              <div className="field-hint">Invitation contains a short-lived secret and is valid for one use only.</div>

              <label className="field-label join-name-label" htmlFor="join-device-name">Name for this computer</label>
              <input
                id="join-device-name"
                className="text-field"
                value={joinName}
                onChange={(event) => setJoinName(event.target.value)}
                maxLength={96}
                placeholder="For example, Office Desktop"
                autoComplete="off"
                disabled={joining || joinResult?.status === "pending" || joinResult?.status === "joined"}
              />

              <label className="join-trust-row">
                <input type="checkbox" checked={joinTrusted} onChange={(event) => setJoinTrusted(event.target.checked)} disabled={joining || joinResult?.status === "pending" || joinResult?.status === "joined"} />
                <span>I received this invitation directly from the cluster owner and trust the cluster I am joining.</span>
              </label>

              {joinError && <p className="agent-error join-error" role="alert">{joinError}</p>}

              {joinResult && (
                <div className={joinResult.status === "joined" ? "integration-notice integration-notice--ready" : joinResult.status === "pending" ? "integration-notice" : "integration-notice integration-notice--warning"}>
                  <StatusDot tone={joinResult.status === "joined" ? "success" : "warning"} />
                  <div>
                    <strong>{joinResult.status === "joined" ? "Computer successfully joined" : joinResult.status === "pending" ? "Waiting for owner approval" : joinResult.status === "rejected" ? "Access request rejected" : joinResult.status === "expired" ? "Invitation expired" : "Join request status"}</strong>
                    <p>{joinResult.status === "joined" ? "The membership certificate and this computer's device identity are saved locally." : joinResult.status === "pending" ? "The owner must approve this request from the My computers screen on the controller computer." : joinResult.status === "rejected" ? "The owner declined this request. Ask for a new invitation if you still need access." : joinResult.status === "expired" ? "This request has expired. Ask the owner to create a fresh invitation." : "HomeCluster returned a status for this device."}</p>
                    {joinResult.cluster_id && <small className="join-result-id">Cluster: {joinResult.cluster_id}</small>}
                    {joinResult.status === "joined" && (
                      <div className="controller-check-area">
                        <button className="button button--secondary device-action-button" disabled={checkingController} onClick={() => void checkControllerConnection()}>{checkingController ? "Checking controller…" : "Check controller connection"}</button>
                        {controllerConnection && <small className="controller-connected">Controller reachable · {controllerConnection.endpoint}</small>}
                        {controllerError && <small className="controller-disconnected">{controllerError}</small>}
                      </div>
                    )}
                  </div>
                </div>
              )}

              <div className="flow-actions">
                <button className="button button--secondary" onClick={goHome} disabled={joining || checkingJoin}>Cancel</button>
                {joinResult?.status === "pending" ? (
                  <button className="button button--primary" disabled={checkingJoin} onClick={() => void refreshJoinStatus()}>{checkingJoin ? "Checking…" : "Check approval status"} <span className="button-arrow">↻</span></button>
                ) : joinResult?.status === "rejected" || joinResult?.status === "expired" ? (
                  <button className="button button--primary" onClick={() => { setJoinResult(null); setInviteCode(""); setJoinTrusted(false); setJoinError(""); }}>Use another invitation <span className="button-arrow">→</span></button>
                ) : (
                  <button className="button button--primary" disabled={!joinTrusted || !inviteCode.trim() || joinName.trim().length === 0 || joining || joinResult?.status === "joined"} onClick={() => void submitJoin()}>{joining ? "Connecting…" : joinResult?.status === "joined" ? "Already connected" : "Request to join"} <span className="button-arrow">→</span></button>
                )}
              </div>
              <p className="join-security-footnote"><span className="info-icon">i</span> HomeCluster checks the invitation signature and pins the LAN TLS connection to the invitation's cluster authority key. Do not accept invitations from unknown sources.</p>
            </div>
          </div>
        )}

        {screen === "devices" && (
          <div className="page-content flow-content devices-content">
            <button className="back-link" onClick={goHome}>← Back to overview</button>
            <div className="flow-header">
              <div className="eyebrow">CLUSTER MEMBERSHIP</div>
              <h1>Manage your computers.</h1>
              <p>Create a one-time invitation, review devices requesting access, and remove a member when needed. New computers are not trusted until you approve them.</p>
            </div>
            {pairingError && <div className="pairing-error" role="alert">{pairingError}</div>}
            <div className="devices-grid">
              <section className="panel invitation-panel">
                <div className="panel-heading">
                  <div>
                    <div className="eyebrow">INVITE A COMPUTER</div>
                    <h2>Share a secure invitation</h2>
                  </div>
                  <span className="status-pill"><StatusDot tone="success" /> ONE-TIME</span>
                </div>
                <p className="device-panel-intro">The invitation expires after five minutes and can be used once. Share it only with the person adding a computer to this cluster.</p>
                {pairingInvite ? (
                  <>
                    <div className="invite-meta">
                      <span>Endpoint</span><strong>{pairingInvite.endpoint}:{pairingInvite.port}</strong>
                      <span>LAN addresses</span><strong>{pairingInvite.endpoints?.join(", ") || pairingInvite.endpoint}</strong>
                      <span>Expires</span><strong>{new Date(pairingInvite.expires_at_utc).toLocaleString()}</strong>
                    </div>
                    <textarea className="invite-json" readOnly rows={8} value={JSON.stringify(pairingInvite, null, 2)} aria-label="One-time pairing invitation JSON" />
                    <div className="invite-actions">
                      <button className="button button--primary" onClick={() => void copyInvitation()}>{inviteCopied ? "Copied invitation" : "Copy invitation JSON"}</button>
                      <button className="button button--secondary" onClick={() => setPairingInvite(null)}>Hide invitation</button>
                    </div>
                    <p className="device-security-note"><span className="info-icon">i</span> This JSON contains a one-time secret. Do not post it publicly or send it to an untrusted person.</p>
                  </>
                ) : (
                  <div className="invite-empty">
                    <div className="invite-empty-icon">＋</div>
                    <strong>No active invitation displayed</strong>
                    <p>Generate a fresh invitation when the other computer is ready to join.</p>
                    <button className="button button--primary" disabled={pairingBusy} onClick={() => void createInvitation()}>{pairingBusy ? "Creating…" : "Create invitation"} <span className="button-arrow">→</span></button>
                  </div>
                )}
              </section>

              <section className="panel pending-panel">
                <div className="panel-heading">
                  <div>
                    <div className="eyebrow">OWNER APPROVAL</div>
                    <h2>Requests waiting for you</h2>
                  </div>
                  <span className="step-count">{pendingDevices.length} pending</span>
                </div>
                {pendingDevices.length === 0 ? (
                  <div className="device-empty">
                    <div className="device-empty-icon">✓</div>
                    <strong>No pending requests</strong>
                    <p>New computer requests will appear here after they present a valid invitation.</p>
                  </div>
                ) : (
                  <div className="device-list">
                    {pendingDevices.map((device) => (
                      <div className="device-list-row" key={device.request_id}>
                        <div className="device-avatar">PC</div>
                        <div className="device-list-copy">
                          <strong>{device.device_name}</strong>
                          <span>{device.device_id}</span>
                          <small>Request expires {new Date(device.expires_at_utc).toLocaleTimeString()}</small>
                        </div>
                        <div className="device-actions">
                          <button className="button button--primary device-action-button" disabled={pairingBusy} onClick={() => void handlePairingAction("approve_pairing_request", device.request_id)}>Approve</button>
                          <button className="button button--secondary device-action-button" disabled={pairingBusy} onClick={() => void handlePairingAction("reject_pairing_request", device.request_id)}>Reject</button>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
                <div className="panel-bottom-actions">
                  <button className="button button--secondary device-action-button" disabled={pairingBusy} onClick={() => void refreshPairing()}>Refresh requests</button>
                </div>
              </section>
            </div>

            <section className="panel members-panel">
              <div className="panel-heading">
                <div>
                  <div className="eyebrow">TRUSTED MEMBERSHIP</div>
                  <h2>Cluster devices</h2>
                </div>
                <span className="step-count">{memberDevices.length} records</span>
              </div>
              {memberDevices.length === 0 ? (
                <p className="member-empty">No approved remote computers yet. This first computer remains the cluster controller.</p>
              ) : (
                <div className="device-list">
                  {memberDevices.map((device) => (
                    <div className="device-list-row" key={device.device_id}>
                      <div className="device-avatar">PC</div>
                      <div className="device-list-copy">
                        <strong>{device.device_name || device.device_id}</strong>
                        <span>{device.status === "active" ? "Approved member" : "Revoked member"}{device.last_seen_utc ? ` · Last seen ${new Date(device.last_seen_utc).toLocaleTimeString()}` : ""}</span>
                      </div>
                      <span className={device.status === "active" ? "member-status member-status--active" : "member-status"}>{device.status.toUpperCase()} · {device.online ? "ONLINE" : "OFFLINE"}</span>
                      {device.status === "active" && <button className="button button--secondary device-action-button" disabled={pairingBusy} onClick={() => void handlePairingAction("revoke_pairing_device", device.device_id)}>Revoke access</button>}
                    </div>
                  ))}
                </div>
              )}
            </section>
          </div>
        )}
      </main>
    </div>
  );
}

export default App;
