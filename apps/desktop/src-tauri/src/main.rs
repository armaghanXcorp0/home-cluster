#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use reqwest::blocking::Client;
use reqwest::Method;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::env;
use std::fs::{self, File};
use std::io::{Read, Seek, SeekFrom};
use std::path::Path;
use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::thread;
use std::time::{Duration, Instant};
use sha2::{Digest, Sha256};
use tauri::{AppHandle, Emitter, Manager, State};

const AGENT_BASE_URL: &str = "http://127.0.0.1:38291";

#[derive(Debug, Deserialize, Serialize)]
struct AgentHealth {
    status: String,
    protocol: String,
    agent_version: String,
    server_time_utc: String,
}

#[derive(Debug, Deserialize, Serialize)]
struct HostInventory {
    hostname: String,
    operating_system: String,
    architecture: String,
    logical_processors: usize,
    collected_at_utc: String,
}

#[derive(Debug, Deserialize, Serialize)]
struct CpuStats {
    utilization_percent: f64,
    logical_processors: usize,
}

#[derive(Debug, Deserialize, Serialize)]
struct MemoryStats {
    total_bytes: u64,
    available_bytes: u64,
    used_bytes: u64,
    used_percent: f64,
}

#[derive(Debug, Deserialize, Serialize)]
struct DiskStats {
    name: String,
    mount_point: String,
    filesystem: Option<String>,
    total_bytes: u64,
    free_bytes: u64,
    available_bytes: u64,
    used_bytes: u64,
    used_percent: f64,
}

#[derive(Debug, Deserialize, Serialize)]
struct NetworkStats {
    available: bool,
    interface_count: usize,
    received_bytes: u64,
    sent_bytes: u64,
}

#[derive(Debug, Deserialize, Serialize)]
struct GPUDevice {
    name: String,
    vendor: String,
    device_id: Option<String>,
    bus_id: Option<String>,
    driver: Option<String>,
    driver_version: Option<String>,
    vram_total_bytes: Option<u64>,
    vram_used_bytes: Option<u64>,
    utilization_percent: Option<f64>,
    temperature_celsius: Option<f64>,
    detection_source: String,
}

#[derive(Debug, Deserialize, Serialize)]
struct ResourceSnapshot {
    collected_at_utc: String,
    cpu: CpuStats,
    memory: MemoryStats,
    #[serde(default)]
    disks: Vec<DiskStats>,
    network: Option<NetworkStats>,
    #[serde(default)]
    gpus: Vec<GPUDevice>,
    #[serde(default)]
    warnings: Vec<String>,
}

#[derive(Debug, Deserialize, Serialize)]
struct ResourceSharingState {
    is_member: bool,
    enabled: bool,
}

#[derive(Debug, Deserialize, Serialize, Clone)]
struct ClusterMetadata {
    id: String,
    name: String,
    controller_id: String,
    created_at_utc: String,
}

#[derive(Debug, Deserialize)]
struct ClusterApiResponse {
    configured: bool,
    cluster: Option<ClusterMetadata>,
}

#[derive(Debug, Serialize)]
struct ClusterCreateRequest<'a> {
    name: &'a str,
}

#[derive(Debug, Serialize)]
struct ClusterState {
    configured: bool,
    cluster: Option<ClusterMetadata>,
}

fn config_directory() -> Result<PathBuf, String> {
    #[cfg(target_os = "windows")]
    {
        return env::var_os("APPDATA")
            .map(PathBuf::from)
            .ok_or_else(|| "Windows APPDATA directory is unavailable".to_string())
            .map(|path| path.join("com.homecluster.desktop"));
    }
    #[cfg(target_os = "macos")]
    {
        return env::var_os("HOME")
            .map(PathBuf::from)
            .ok_or_else(|| "Home directory is unavailable".to_string())
            .map(|path| path.join("Library/Application Support/com.homecluster.desktop"));
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        if let Some(path) = env::var_os("XDG_CONFIG_HOME") {
            return Ok(PathBuf::from(path).join("com.homecluster.desktop"));
        }
        return env::var_os("HOME")
            .map(PathBuf::from)
            .ok_or_else(|| "Home directory is unavailable".to_string())
            .map(|path| path.join(".config/com.homecluster.desktop"));
    }
    #[allow(unreachable_code)]
    Err("Unsupported operating system".to_string())
}

fn agent_client() -> Result<(Client, String), String> {
    agent_client_with_timeout(Duration::from_secs(3))
}

fn agent_client_with_timeout(timeout: Duration) -> Result<(Client, String), String> {
    let token_path = config_directory()?.join("agent.token");
    let token = fs::read_to_string(&token_path)
        .map_err(|_| "Agent token not found. Start the HomeCluster agent first.".to_string())?
        .trim()
        .to_string();
    if token.len() != 64 || !token.bytes().all(|byte| byte.is_ascii_hexdigit()) {
        return Err("Agent token file is invalid.".to_string());
    }
    let client = Client::builder()
        .timeout(timeout)
        .no_proxy()
        .build()
        .map_err(|_| "Could not initialize the local agent connection.".to_string())?;
    Ok((client, token))
}

#[tauri::command]
fn agent_health() -> Result<AgentHealth, String> {
    let (client, token) = agent_client()?;
    client
        .get(format!("{AGENT_BASE_URL}/v1/health"))
        .bearer_auth(token)
        .send()
        .map_err(|_| "HomeCluster agent is not responding on this computer.".to_string())?
        .error_for_status()
        .map_err(|_| "HomeCluster agent rejected the local health request.".to_string())?
        .json::<AgentHealth>()
        .map_err(|_| "HomeCluster agent returned an invalid health response.".to_string())
}

#[tauri::command]
fn agent_inventory() -> Result<HostInventory, String> {
    let (client, token) = agent_client()?;
    client
        .get(format!("{AGENT_BASE_URL}/v1/inventory"))
        .bearer_auth(token)
        .send()
        .map_err(|_| "HomeCluster agent is not responding on this computer.".to_string())?
        .error_for_status()
        .map_err(|_| "HomeCluster agent rejected the local inventory request.".to_string())?
        .json::<HostInventory>()
        .map_err(|_| "HomeCluster agent returned an invalid inventory response.".to_string())
}

#[tauri::command]
fn agent_resources() -> Result<ResourceSnapshot, String> {
    let (client, token) = agent_client_with_timeout(Duration::from_secs(5))?;
    client
        .get(format!("{AGENT_BASE_URL}/v1/resources"))
        .bearer_auth(token)
        .send()
        .map_err(|_| "Could not read this computer's resource measurements.".to_string())?
        .error_for_status()
        .map_err(|_| "The local agent could not collect resource measurements.".to_string())?
        .json::<ResourceSnapshot>()
        .map_err(|_| "The local agent returned an invalid resource snapshot.".to_string())
}

fn resource_sharing_request(method: Method, enabled: Option<bool>) -> Result<ResourceSharingState, String> {
    let (client, token) = agent_client()?;
    let mut request = client
        .request(method, format!("{AGENT_BASE_URL}/v1/resources/sharing"))
        .bearer_auth(token);
    if let Some(value) = enabled {
        request = request.json(&serde_json::json!({ "enabled": value }));
    }
    request
        .send()
        .map_err(|_| "HomeCluster agent is not responding on this computer.".to_string())?
        .error_for_status()
        .map_err(|_| "The local agent could not update the resource-sharing setting.".to_string())?
        .json::<ResourceSharingState>()
        .map_err(|_| "The local agent returned an invalid resource-sharing response.".to_string())
}

#[tauri::command]
fn get_resource_sharing_state() -> Result<ResourceSharingState, String> {
    resource_sharing_request(Method::GET, None)
}

#[tauri::command]
fn set_resource_sharing_enabled(enabled: bool) -> Result<ResourceSharingState, String> {
    resource_sharing_request(Method::POST, Some(enabled))
}


fn valid_artifact_id(id: &str) -> bool {
    id.len() == 64 && id.bytes().all(|byte| byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte))
}

fn valid_artifact_path(path: &str) -> bool {
    if path == "/v1/artifacts" || path == "/v1/artifacts/remote" {
        return true;
    }
    let Some(tail) = path.strip_prefix("/v1/artifacts/") else { return false; };
    let parts: Vec<&str> = tail.split('/').collect();
    if parts.is_empty() || !valid_artifact_id(parts[0]) {
        return false;
    }
    if parts.len() == 1 {
        return true;
    }
    if parts.len() == 2 {
        return matches!(parts[1], "complete" | "publish" | "sync" | "delete");
    }
    parts.len() == 3
        && parts[1] == "chunks"
        && !parts[2].is_empty()
        && parts[2].bytes().all(|byte| byte.is_ascii_digit())
        && parts[2].parse::<usize>().map(|value| value < 1024).unwrap_or(false)
}

fn workload_request(method: Method, path: &str, body: Option<Value>) -> Result<Value, String> {
    let allowed = path == "/v1/compute/policy"
        || path == "/v1/training/runtime"
        || path == "/v1/training/benchmark"
        || path == "/v1/training/steps"
        || path == "/v1/training/runs"
        || path == "/v1/training/restore"
        || path == "/v1/training/start"
        || path == "/v1/training/control"
        || path == "/v1/tasks"
        || path.strip_prefix("/v1/tasks/").map(|tail| {
            let parts: Vec<&str> = tail.split('/').collect();
            parts.len() == 2 && parts[1] == "cancel"
                && parts[0].len() == 32
                && parts[0].bytes().all(|byte| byte.is_ascii_hexdigit())
        }).unwrap_or(false)
        || valid_artifact_path(path);
    if !allowed {
        return Err("Invalid local workload or artifact request path.".to_string());
    }
    let timeout = if path == "/v1/training/runtime" {
        Duration::from_secs(25)
    } else if path == "/v1/training/benchmark" {
        Duration::from_secs(50)
    } else if path.contains("/publish") || path.contains("/sync") || path.contains("/complete") {
        Duration::from_secs(20 * 60)
    } else {
        Duration::from_secs(8)
    };
    let (client, token) = agent_client_with_timeout(timeout)?;
    let mut request = client
        .request(method, format!("{AGENT_BASE_URL}{path}"))
        .bearer_auth(token);
    if let Some(payload) = body {
        request = request.json(&payload);
    }
    let response = request
        .send()
        .map_err(|_| "HomeCluster agent is not responding on this computer.".to_string())?;
    let status = response.status();
    if !status.is_success() {
        let detail = response.text().unwrap_or_default();
        return Err(if detail.trim().is_empty() {
            format!("The local agent rejected the workload request ({status}).")
        } else {
            detail.trim().to_string()
        });
    }
    if status == reqwest::StatusCode::NO_CONTENT {
        return Ok(Value::Null);
    }
    response.json::<Value>()
        .map_err(|_| "The local agent returned an invalid workload response.".to_string())
}


#[derive(Clone, Serialize)]
struct ArtifactProgressEvent<'a> {
    artifact_id: &'a str,
    uploaded_chunks: usize,
    total_chunks: usize,
    phase: &'a str,
}

fn sha256_hex(bytes: &[u8]) -> String {
    let digest = Sha256::digest(bytes);
    let mut value = String::with_capacity(64);
    for byte in digest {
        use std::fmt::Write as _;
        let _ = write!(&mut value, "{byte:02x}");
    }
    value
}

fn post_artifact_chunk(
    client: &Client,
    token: &str,
    artifact_id: &str,
    index: usize,
    bytes: Vec<u8>,
) -> Result<(), String> {
    let url = format!("{AGENT_BASE_URL}/v1/artifacts/{artifact_id}/chunks/{index}");
    let response = client
        .post(url)
        .bearer_auth(token)
        .header(reqwest::header::CONTENT_TYPE, "application/octet-stream")
        .body(bytes)
        .send()
        .map_err(|_| format!("Could not upload artifact chunk {index} to the local agent."))?;
    let status = response.status();
    if !status.is_success() {
        let detail = response.text().unwrap_or_default();
        return Err(if detail.trim().is_empty() {
            format!("The local agent rejected artifact chunk {index} ({status}).")
        } else {
            detail.trim().to_string()
        });
    }
    Ok(())
}

fn stage_artifact_file_blocking(
    app: AppHandle,
    file_path: String,
    kind: String,
    visibility: String,
) -> Result<Value, String> {
    const CHUNK_BYTES: usize = 1 << 20;
    const MAX_FILE_BYTES: u64 = 1 << 30;

    if !matches!(kind.as_str(), "dataset" | "model" | "checkpoint") {
        return Err("Artifact type must be dataset, model or checkpoint.".to_string());
    }
    if !matches!(visibility.as_str(), "private" | "cluster") {
        return Err("Artifact visibility must be private or cluster.".to_string());
    }

    let selected_path = Path::new(&file_path);
    let link_metadata = fs::symlink_metadata(selected_path)
        .map_err(|_| "The selected artifact file could not be inspected.".to_string())?;
    if link_metadata.file_type().is_symlink() || !link_metadata.is_file() {
        return Err("Choose a regular file, not a folder or symbolic link.".to_string());
    }
    let mut file = File::open(selected_path)
        .map_err(|_| "The selected artifact file could not be opened.".to_string())?;
    let metadata = file.metadata()
        .map_err(|_| "The selected artifact file could not be inspected.".to_string())?;
    let size = metadata.len();
    if size == 0 || size > MAX_FILE_BYTES {
        return Err(format!("Artifact size must be between 1 byte and {MAX_FILE_BYTES} bytes (1 GiB)."));
    }
    let name = selected_path.file_name()
        .and_then(|value| value.to_str())
        .ok_or_else(|| "The selected file name is not valid UTF-8.".to_string())?
        .to_string();
    if name.len() > 128 || name.trim() != name || name == "." || name == ".." || name.contains('/') || name.contains('\\') {
        return Err("The selected file name is not supported.".to_string());
    }

    // First pass: hash the complete file and every fixed-size chunk without
    // loading the whole dataset/model into memory.
    let total_chunks = ((size + CHUNK_BYTES as u64 - 1) / CHUNK_BYTES as u64) as usize;
    let mut file_hash = Sha256::new();
    let mut chunk_hashes = Vec::with_capacity(total_chunks);
    let mut buffer = vec![0u8; CHUNK_BYTES];
    let mut remaining = size;
    while remaining > 0 {
        let count = remaining.min(CHUNK_BYTES as u64) as usize;
        file.read_exact(&mut buffer[..count])
            .map_err(|_| "The selected file changed or could not be read while hashing.".to_string())?;
        file_hash.update(&buffer[..count]);
        chunk_hashes.push(sha256_hex(&buffer[..count]));
        remaining -= count as u64;
    }
    let artifact_id = {
        let digest = file_hash.finalize();
        let mut value = String::with_capacity(64);
        for byte in digest {
            use std::fmt::Write as _;
            let _ = write!(&mut value, "{byte:02x}");
        }
        value
    };

    let manifest = serde_json::json!({
        "sha256": artifact_id,
        "name": name,
        "kind": kind,
        "visibility": visibility,
        "size_bytes": size,
        "chunk_sha256": chunk_hashes
    });
    let (client, token) = agent_client_with_timeout(Duration::from_secs(180))?;
    let created = client
        .post(format!("{AGENT_BASE_URL}/v1/artifacts"))
        .bearer_auth(&token)
        .json(&manifest)
        .send()
        .map_err(|_| "HomeCluster agent could not create the local artifact manifest.".to_string())?;
    let status = created.status();
    if !status.is_success() {
        let detail = created.text().unwrap_or_default();
        return Err(if detail.trim().is_empty() {
            format!("The local agent rejected the artifact manifest ({status}).")
        } else {
            detail.trim().to_string()
        });
    }
    let _ = created.json::<Value>()
        .map_err(|_| "The local agent returned an invalid artifact manifest.".to_string())?;

    // Second pass: send one bounded chunk at a time. The Go agent checks every
    // chunk against the hashes from the first pass, detecting file mutation.
    file.seek(SeekFrom::Start(0))
        .map_err(|_| "The selected file could not be rewound for upload.".to_string())?;
    let mut remaining = size;
    for index in 0..total_chunks {
        let count = remaining.min(CHUNK_BYTES as u64) as usize;
        file.read_exact(&mut buffer[..count])
            .map_err(|_| "The selected file changed or could not be read during upload.".to_string())?;
        post_artifact_chunk(&client, &token, &artifact_id, index, buffer[..count].to_vec())?;
        remaining -= count as u64;
        let _ = app.emit("artifact-progress", ArtifactProgressEvent {
            artifact_id: &artifact_id,
            uploaded_chunks: index + 1,
            total_chunks,
            phase: "uploading",
        });
    }
    let completed = workload_request(
        Method::POST,
        &format!("/v1/artifacts/{artifact_id}/complete"),
        None,
    )?;
    let _ = app.emit("artifact-progress", ArtifactProgressEvent {
        artifact_id: &artifact_id,
        uploaded_chunks: total_chunks,
        total_chunks,
        phase: "complete",
    });
    Ok(completed)
}


#[tauri::command]
async fn pick_artifact_file(app: AppHandle) -> Result<Option<String>, String> {
    tauri::async_runtime::spawn_blocking(move || {
        use tauri_plugin_dialog::DialogExt;
        let selected = app.dialog().file().blocking_pick_file();
        match selected {
            Some(path) => path
                .into_path()
                .map(|path| Some(path.to_string_lossy().to_string()))
                .map_err(|_| "The selected file path could not be resolved.".to_string()),
            None => Ok(None),
        }
    })
    .await
    .map_err(|_| "The file picker stopped unexpectedly.".to_string())?
}


#[tauri::command]
async fn stage_artifact_file(
    app: AppHandle,
    file_path: String,
    kind: String,
    visibility: String,
) -> Result<Value, String> {
    tauri::async_runtime::spawn_blocking(move || {
        stage_artifact_file_blocking(app, file_path, kind, visibility)
    })
    .await
    .map_err(|_| "Artifact staging worker stopped unexpectedly.".to_string())?
}

#[tauri::command]
fn list_artifacts() -> Result<Value, String> {
    workload_request(Method::GET, "/v1/artifacts", None)
}

#[tauri::command]
fn list_remote_artifacts() -> Result<Value, String> {
    workload_request(Method::GET, "/v1/artifacts/remote", None)
}

#[tauri::command]
fn publish_artifact(artifact_id: String) -> Result<Value, String> {
    if !valid_artifact_id(&artifact_id) {
        return Err("Artifact ID is not a valid SHA-256 digest.".to_string());
    }
    workload_request(
        Method::POST,
        &format!("/v1/artifacts/{artifact_id}/publish"),
        None,
    )
}

#[tauri::command]
fn sync_artifact(artifact_id: String) -> Result<Value, String> {
    if !valid_artifact_id(&artifact_id) {
        return Err("Artifact ID is not a valid SHA-256 digest.".to_string());
    }
    workload_request(
        Method::POST,
        &format!("/v1/artifacts/{artifact_id}/sync"),
        None,
    )
}

#[tauri::command]
fn delete_artifact(artifact_id: String) -> Result<Value, String> {
    if !valid_artifact_id(&artifact_id) {
        return Err("Artifact ID is not a valid SHA-256 digest.".to_string());
    }
    workload_request(
        Method::POST,
        &format!("/v1/artifacts/{artifact_id}/delete"),
        None,
    )
}



fn validate_controller_backup_passphrase(passphrase: &str) -> Result<(), String> {
    if !(12..=1024).contains(&passphrase.len())
        || !passphrase.bytes().all(|byte| (33..=126).contains(&byte))
    {
        return Err("Use a password of 12–1,024 printable ASCII characters without spaces.".to_string());
    }
    Ok(())
}

#[tauri::command]
async fn export_controller_backup(app: AppHandle, passphrase: String) -> Result<Option<String>, String> {
    validate_controller_backup_passphrase(&passphrase)?;
    tauri::async_runtime::spawn_blocking(move || {
        use tauri_plugin_dialog::DialogExt;
        let selected = app.dialog().file()
            .add_filter("HomeCluster encrypted backup", &["hcbak"])
            .set_file_name("homecluster-controller.hcbak")
            .blocking_save_file();
        let Some(selected) = selected else { return Ok(None); };
        let path = selected.into_path()
            .map_err(|_| "The selected backup destination could not be resolved.".to_string())?;
        let (client, token) = agent_client_with_timeout(Duration::from_secs(180))?;
        let response = client
            .post(format!("{AGENT_BASE_URL}/v1/backup/export"))
            .bearer_auth(token)
            .json(&serde_json::json!({ "passphrase": passphrase }))
            .send()
            .map_err(|_| "HomeCluster could not create the encrypted controller backup.".to_string())?;
        let status = response.status();
        if !status.is_success() {
            let detail = response.text().unwrap_or_default();
            return Err(if detail.trim().is_empty() {
                format!("Controller backup failed ({status}).")
            } else { detail.trim().to_string() });
        }
        if response.content_length().unwrap_or(0) > (128 << 20) {
            return Err("The controller backup exceeds the 128 MiB limit.".to_string());
        }
        let data = response.bytes()
            .map_err(|_| "The encrypted controller backup could not be read.".to_string())?;
        if data.is_empty() || data.len() > (128 << 20) {
            return Err("The controller backup is empty or exceeds the 128 MiB limit.".to_string());
        }
        fs::write(&path, &data)
            .map_err(|_| "The encrypted controller backup could not be saved to the selected location.".to_string())?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let _ = fs::set_permissions(&path, fs::Permissions::from_mode(0o600));
        }
        Ok(Some(path.to_string_lossy().to_string()))
    })
    .await
    .map_err(|_| "The controller backup worker stopped unexpectedly.".to_string())?
}

#[tauri::command]
async fn restore_controller_backup(app: AppHandle, passphrase: String) -> Result<Value, String> {
    validate_controller_backup_passphrase(&passphrase)?;
    tauri::async_runtime::spawn_blocking(move || {
        use tauri_plugin_dialog::DialogExt;
        let selected = app.dialog().file()
            .add_filter("HomeCluster encrypted backup", &["hcbak"])
            .blocking_pick_file();
        let Some(selected) = selected else {
            return Err("No controller backup file was selected.".to_string());
        };
        let path = selected.into_path()
            .map_err(|_| "The selected controller backup path could not be resolved.".to_string())?;
        let metadata = fs::metadata(&path)
            .map_err(|_| "The selected controller backup file could not be inspected.".to_string())?;
        if !metadata.is_file() || metadata.len() == 0 || metadata.len() > (128 << 20) {
            return Err("Choose a non-empty controller backup file no larger than 128 MiB.".to_string());
        }
        let data = fs::read(&path)
            .map_err(|_| "The selected controller backup file could not be read.".to_string())?;
        let (client, token) = agent_client_with_timeout(Duration::from_secs(180))?;
        let response = client
            .post(format!("{AGENT_BASE_URL}/v1/backup/restore"))
            .bearer_auth(token)
            .header("X-HomeCluster-Backup-Passphrase", passphrase)
            .header(reqwest::header::CONTENT_TYPE, "application/vnd.homecluster.controller-backup+json")
            .body(data)
            .send()
            .map_err(|_| "HomeCluster could not restore the controller backup.".to_string())?;
        let status = response.status();
        if !status.is_success() {
            let detail = response.text().unwrap_or_default();
            return Err(if detail.trim().is_empty() {
                format!("Controller restore failed ({status}).")
            } else { detail.trim().to_string() });
        }
        response.json::<Value>()
            .map_err(|_| "The local agent returned an invalid controller restore response.".to_string())
    })
    .await
    .map_err(|_| "The controller restore worker stopped unexpectedly.".to_string())?
}

#[tauri::command]
fn get_training_runtime() -> Result<Value, String> {
    workload_request(Method::GET, "/v1/training/runtime", None)
}

#[tauri::command]
fn run_transformer_benchmark(backend: String, steps: usize) -> Result<Value, String> {
    let normalized = backend.trim().to_ascii_lowercase();
    if normalized != "auto" && normalized != "cpu" && normalized != "gpu" {
        return Err("Benchmark backend must be auto, cpu or gpu.".to_string());
    }
    if steps == 0 || steps > 20 {
        return Err("Choose between 1 and 20 Transformer benchmark steps.".to_string());
    }
    workload_request(
        Method::POST,
        "/v1/training/benchmark",
        Some(serde_json::json!({ "backend": normalized, "steps": steps })),
    )
}

#[tauri::command]
fn get_compute_policy() -> Result<Value, String> {
    workload_request(Method::GET, "/v1/compute/policy", None)
}

#[tauri::command]
fn set_compute_policy(
    enabled: bool,
    cpu_workers: usize,
    memory_limit_bytes: u64,
) -> Result<Value, String> {
    if cpu_workers == 0 || cpu_workers > 64 || memory_limit_bytes < (64 << 20) {
        return Err("Choose between 1 and 64 CPU workers and at least 64 MiB of memory.".to_string());
    }
    workload_request(
        Method::POST,
        "/v1/compute/policy",
        Some(serde_json::json!({
            "enabled": enabled,
            "cpu_workers": cpu_workers,
            "memory_limit_bytes": memory_limit_bytes
        })),
    )
}

#[tauri::command]
fn list_workload_tasks() -> Result<Value, String> {
    workload_request(Method::GET, "/v1/tasks", None)
}

#[tauri::command]
fn list_tiny_lm_training_runs() -> Result<Value, String> {
    workload_request(Method::GET, "/v1/training/runs", None)
}

#[tauri::command]
fn create_tiny_lm_training_step(run_id: String, seed: i64, world_size: usize, text: String) -> Result<Value, String> {
    if text.len() < 2 || text.len() > 16384 {
        return Err("Training text must contain between 2 and 16,384 UTF-8 bytes.".to_string());
    }
    workload_request(
        Method::POST,
        "/v1/training/steps",
        Some(serde_json::json!({
            "run_id": run_id,
            "seed": seed,
            "world_size": world_size,
            "text": text,
        })),
    )
}

#[tauri::command]
fn restore_tiny_lm_training_run(run_id: String, checkpoint_sha256: String, text: String) -> Result<Value, String> {
    if run_id.trim().is_empty() || run_id.len() > 128 {
        return Err("Training run ID must contain between 1 and 128 UTF-8 bytes.".to_string());
    }
    if checkpoint_sha256.len() != 64
        || !checkpoint_sha256.bytes().all(|byte| byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte))
    {
        return Err("Checkpoint SHA-256 must contain 64 lowercase hexadecimal characters.".to_string());
    }
    if text.len() < 2 || text.len() > 16384 {
        return Err("Training text must contain between 2 and 16,384 UTF-8 bytes.".to_string());
    }
    workload_request(
        Method::POST,
        "/v1/training/restore",
        Some(serde_json::json!({
            "run_id": run_id,
            "checkpoint_sha256": checkpoint_sha256,
            "text": text,
        })),
    )
}

#[tauri::command]
fn start_tiny_lm_training_run(run_id: String, seed: i64, world_size: usize, text: String, target_steps: u64) -> Result<Value, String> {
    if run_id.trim().is_empty() || run_id.len() > 128 {
        return Err("Training run ID must contain between 1 and 128 UTF-8 bytes.".to_string());
    }
    if text.len() < 2 || text.len() > 16384 {
        return Err("Training text must contain between 2 and 16,384 UTF-8 bytes.".to_string());
    }
    if !(1..=10000).contains(&target_steps) {
        return Err("Automatic training target must be between 1 and 10,000 global steps.".to_string());
    }
    if !(1..=64).contains(&world_size) {
        return Err("Worker shards must be between 1 and 64.".to_string());
    }
    workload_request(
        Method::POST,
        "/v1/training/start",
        Some(serde_json::json!({
            "run_id": run_id,
            "seed": seed,
            "world_size": world_size,
            "text": text,
            "target_steps": target_steps,
        })),
    )
}

#[tauri::command]
fn set_tiny_lm_training_run_state(run_id: String, action: String) -> Result<Value, String> {
    if run_id.trim().is_empty() || run_id.len() > 128 {
        return Err("Training run ID must contain between 1 and 128 UTF-8 bytes.".to_string());
    }
    if action != "pause" && action != "resume" {
        return Err("Training action must be pause or resume.".to_string());
    }
    workload_request(
        Method::POST,
        "/v1/training/control",
        Some(serde_json::json!({
            "run_id": run_id,
            "action": action,
        })),
    )
}

#[tauri::command]
fn create_matrix_workload(size: usize, seed: i64) -> Result<Value, String> {
    if !(8..=128).contains(&size) {
        return Err("Matrix size must be between 8 and 128.".to_string());
    }
    if !(-1_000_000_000..=1_000_000_000).contains(&seed) {
        return Err("Matrix seed is outside the supported range.".to_string());
    }
    workload_request(
        Method::POST,
        "/v1/tasks",
        Some(serde_json::json!({
            "kind": "matrix-multiply",
            "payload": { "size": size, "seed": seed }
        })),
    )
}

#[tauri::command]
fn cancel_workload_task(task_id: String) -> Result<Value, String> {
    validate_path_component(&task_id)?;
    workload_request(
        Method::POST,
        &format!("/v1/tasks/{task_id}/cancel"),
        None,
    )
}

#[tauri::command]
fn get_cluster() -> Result<ClusterState, String> {
    let (client, token) = agent_client()?;
    let response = client
        .get(format!("{AGENT_BASE_URL}/v1/cluster"))
        .bearer_auth(token)
        .send()
        .map_err(|_| "Could not read local cluster status.".to_string())?
        .error_for_status()
        .map_err(|_| "The local agent rejected the cluster status request.".to_string())?
        .json::<ClusterApiResponse>()
        .map_err(|_| "The local agent returned an invalid cluster status.".to_string())?;
    Ok(ClusterState {
        configured: response.configured,
        cluster: response.cluster,
    })
}

#[tauri::command]
fn create_cluster(name: String) -> Result<ClusterState, String> {
    let normalized = name.trim();
    if normalized.len() < 3 || normalized.len() > 32 {
        return Err("Cluster name must contain between 3 and 32 characters.".to_string());
    }
    let (client, token) = agent_client()?;
    let response = client
        .post(format!("{AGENT_BASE_URL}/v1/cluster"))
        .bearer_auth(token)
        .json(&ClusterCreateRequest { name: normalized })
        .send()
        .map_err(|_| "Could not send the cluster setup request to the local agent.".to_string())?
        .error_for_status()
        .map_err(|error| format!("Cluster setup was rejected: {error}"))?
        .json::<ClusterApiResponse>()
        .map_err(|_| "The local agent returned an invalid cluster setup response.".to_string())?;
    Ok(ClusterState {
        configured: response.configured,
        cluster: response.cluster,
    })
}

fn validate_path_component(value: &str) -> Result<(), String> {
    if value.is_empty()
        || value.len() > 96
        || !value.bytes().all(|byte| byte.is_ascii_alphanumeric() || byte == b'-' || byte == b'_')
    {
        return Err("Invalid local pairing identifier.".to_string());
    }
    Ok(())
}

fn pairing_request(method: Method, path: &str) -> Result<Value, String> {
    if !path.starts_with("/v1/pairing/") || path.contains("..") {
        return Err("Invalid local pairing request path.".to_string());
    }
    let (client, token) = agent_client()?;
    let response = client
        .request(method, format!("{AGENT_BASE_URL}{path}"))
        .bearer_auth(token)
        .send()
        .map_err(|_| "HomeCluster agent is not responding. Start the agent and try again.".to_string())?;
    let status = response.status();
    if !status.is_success() {
        let detail = response.text().unwrap_or_default();
        let detail = detail.trim();
        return Err(if detail.is_empty() {
            format!("The local agent rejected the pairing request ({status}).")
        } else {
            detail.to_string()
        });
    }
    if status == reqwest::StatusCode::NO_CONTENT {
        return Ok(Value::Null);
    }
    response.json::<Value>()
        .map_err(|_| "The local agent returned an invalid pairing response.".to_string())
}

#[tauri::command]
fn create_pairing_invitation() -> Result<Value, String> {
    pairing_request(Method::POST, "/v1/pairing/invitations")
}

#[tauri::command]
fn list_pairing_pending() -> Result<Value, String> {
    pairing_request(Method::GET, "/v1/pairing/pending")
}

#[tauri::command]
fn list_pairing_devices() -> Result<Value, String> {
    pairing_request(Method::GET, "/v1/pairing/devices")
}

#[tauri::command]
fn approve_pairing_request(request_id: String) -> Result<Value, String> {
    validate_path_component(&request_id)?;
    pairing_request(Method::POST, &format!("/v1/pairing/pending/{request_id}/approve"))
}

#[tauri::command]
fn reject_pairing_request(request_id: String) -> Result<Value, String> {
    validate_path_component(&request_id)?;
    pairing_request(Method::POST, &format!("/v1/pairing/pending/{request_id}/reject"))
}

#[tauri::command]
fn revoke_pairing_device(device_id: String) -> Result<Value, String> {
    validate_path_component(&device_id)?;
    pairing_request(Method::POST, &format!("/v1/pairing/devices/{device_id}/revoke"))
}

#[derive(Debug, Serialize)]
struct JoinRequest<'a> {
    invitation_json: &'a str,
    device_name: &'a str,
}

fn join_api_request(method: Method, path: &str, body: Option<&JoinRequest<'_>>) -> Result<Value, String> {
    if path != "/v1/join" && path != "/v1/join/status" && path != "/v1/join/leave" {
        return Err("Invalid local join request path.".to_string());
    }
    let (client, token) = agent_client_with_timeout(Duration::from_secs(15))?;
    let mut request = client
        .request(method, format!("{AGENT_BASE_URL}{path}"))
        .bearer_auth(token);
    if let Some(payload) = body {
        request = request.json(payload);
    }
    let response = request
        .send()
        .map_err(|_| "HomeCluster agent is not responding. Start the agent and try again.".to_string())?;
    let status = response.status();
    if !status.is_success() {
        let detail = response.text().unwrap_or_default();
        return Err(if detail.trim().is_empty() {
            format!("The local agent rejected the join request ({status}).")
        } else {
            detail.trim().to_string()
        });
    }
    response.json::<Value>()
        .map_err(|_| "The local agent returned an invalid join response.".to_string())
}

#[tauri::command]
fn join_cluster(invitation_json: String, device_name: String) -> Result<Value, String> {
    if invitation_json.trim().is_empty() || invitation_json.len() > 16 * 1024 {
        return Err("Paste a valid HomeCluster invitation first.".to_string());
    }
    if device_name.trim().is_empty() || device_name.len() > 96 {
        return Err("Computer name must contain between 1 and 96 characters.".to_string());
    }
    join_api_request(
        Method::POST,
        "/v1/join",
        Some(&JoinRequest { invitation_json: invitation_json.trim(), device_name: device_name.trim() }),
    )
}

#[tauri::command]
fn get_join_status() -> Result<Value, String> {
    join_api_request(Method::GET, "/v1/join/status", None)
}

#[tauri::command]
fn leave_cluster() -> Result<Value, String> {
    join_api_request(Method::POST, "/v1/join/leave", None)
}

#[tauri::command]
fn discover_devices(seconds: Option<u8>) -> Result<Value, String> {
    let window = seconds.unwrap_or(4);
    if !(1..=10).contains(&window) {
        return Err("Discovery duration must be between 1 and 10 seconds.".to_string());
    }
    let (client, token) = agent_client_with_timeout(Duration::from_secs(window as u64 + 4))?;
    let response = client
        .get(format!("{AGENT_BASE_URL}/v1/discovery?seconds={window}"))
        .bearer_auth(token)
        .send()
        .map_err(|_| "Could not reach the local HomeCluster agent to scan the network.".to_string())?
        .error_for_status()
        .map_err(|_| "The local agent could not scan the network. Check that multicast discovery is enabled.".to_string())?;
    response.json::<Value>()
        .map_err(|_| "The local agent returned invalid discovery data.".to_string())
}

#[tauri::command]
fn get_controller_connection_status() -> Result<Value, String> {
    let (client, token) = agent_client_with_timeout(Duration::from_secs(12))?;
    let response = client
        .get(format!("{AGENT_BASE_URL}/v1/join/controller-health"))
        .bearer_auth(token)
        .send()
        .map_err(|_| "Could not check the connected cluster controller.".to_string())?
        .error_for_status()
        .map_err(|_| "The connected cluster controller is not reachable or the membership is missing.".to_string())?;
    response.json::<Value>()
        .map_err(|_| "The cluster controller returned invalid status data.".to_string())
}

/// Holds the agent process started by this desktop session. Dropping
/// std::process::Child does not terminate the child, so the node agent keeps
/// running when the desktop window closes and is restarted on the next app launch.
struct ManagedAgent(Mutex<Option<Child>>);

fn bundled_agent_path(app: &AppHandle) -> Result<PathBuf, String> {
    if let Some(override_path) = env::var_os("HOMECLUSTER_AGENT_PATH") {
        let path = PathBuf::from(override_path);
        if path.is_file() {
            return Ok(path);
        }
        return Err("HOMECLUSTER_AGENT_PATH does not point to a file.".to_string());
    }

    let resource_dir = app
        .path()
        .resource_dir()
        .map_err(|_| "Could not locate HomeCluster's installed resource directory.".to_string())?;
    let file_name = if cfg!(target_os = "windows") {
        "homecluster-agent.exe"
    } else {
        "homecluster-agent"
    };
    let candidates = [
        resource_dir.join("binaries").join(file_name),
        resource_dir.join(file_name),
    ];
    candidates
        .into_iter()
        .find(|path| path.is_file())
        .ok_or_else(|| format!(
            "The bundled HomeCluster background agent is missing. Reinstall the desktop app. Looked in {}.",
            resource_dir.display()
        ))
}

#[tauri::command]
fn ensure_agent_running(app: AppHandle, managed: State<'_, ManagedAgent>) -> Result<String, String> {
    if agent_health().is_ok() {
        return Ok("already_running".to_string());
    }

    let mut child_slot = managed.0.lock()
        .map_err(|_| "The HomeCluster background-service manager is unavailable.".to_string())?;

    if let Some(child) = child_slot.as_mut() {
        match child.try_wait() {
            Ok(None) => {}
            Ok(Some(_)) => { child_slot.take(); }
            Err(error) => return Err(format!("Could not inspect the HomeCluster agent process: {error}")),
        }
    }

    if child_slot.is_none() {
        let agent_path = bundled_agent_path(&app)?;
        let mut command = Command::new(&agent_path);
        command.arg("serve")
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null());

        #[cfg(target_os = "windows")]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x08000000;
            command.creation_flags(CREATE_NO_WINDOW);
        }

        let child = command.spawn().map_err(|error| format!(
            "Could not start the bundled HomeCluster agent at {}: {error}",
            agent_path.display()
        ))?;
        *child_slot = Some(child);
    }

    let deadline = Instant::now() + Duration::from_secs(12);
    loop {
        if agent_health().is_ok() {
            return Ok("started".to_string());
        }
        if let Some(child) = child_slot.as_mut() {
            match child.try_wait() {
                Ok(Some(status)) => {
                    child_slot.take();
                    return Err(format!("The HomeCluster background agent stopped before becoming ready ({status})."));
                }
                Ok(None) => {}
                Err(error) => return Err(format!("Could not inspect the HomeCluster agent process: {error}")),
            }
        }
        if Instant::now() >= deadline {
            return Err("The HomeCluster background agent did not become ready within 12 seconds. Check your security software and try again.".to_string());
        }
        thread::sleep(Duration::from_millis(150));
    }
}

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_autostart::init(
            tauri_plugin_autostart::MacosLauncher::LaunchAgent,
            None,
        ))
        .setup(|app| {
            app.manage(ManagedAgent(Mutex::new(None)));
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            ensure_agent_running,
            agent_health,
            agent_inventory,
            agent_resources,
            get_resource_sharing_state,
            set_resource_sharing_enabled,
            get_compute_policy,
            get_training_runtime,
            run_transformer_benchmark,
            set_compute_policy,
            list_workload_tasks,
            create_matrix_workload,
            create_tiny_lm_training_step,
            list_tiny_lm_training_runs,
            restore_tiny_lm_training_run,
            start_tiny_lm_training_run,
            set_tiny_lm_training_run_state,
            cancel_workload_task,
            pick_artifact_file,
            stage_artifact_file,
            list_artifacts,
            list_remote_artifacts,
            publish_artifact,
            sync_artifact,
            delete_artifact,
            export_controller_backup,
            restore_controller_backup,
            get_cluster,
            create_cluster,
            create_pairing_invitation,
            list_pairing_pending,
            list_pairing_devices,
            approve_pairing_request,
            reject_pairing_request,
            revoke_pairing_device,
            join_cluster,
            get_join_status,
            leave_cluster,
            discover_devices,
            get_controller_connection_status
        ])
        .run(tauri::generate_context!())
        .expect("failed to run HomeCluster desktop application");
}
