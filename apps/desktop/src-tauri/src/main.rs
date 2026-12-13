#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use reqwest::blocking::Client;
use reqwest::Method;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::env;
use std::fs;
use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::thread;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, State};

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


fn workload_request(method: Method, path: &str, body: Option<Value>) -> Result<Value, String> {
    let allowed = path == "/v1/compute/policy"
        || path == "/v1/training/runtime"
        || path == "/v1/tasks"
        || path.strip_prefix("/v1/tasks/").map(|tail| {
            let parts: Vec<&str> = tail.split('/').collect();
            parts.len() == 2 && parts[1] == "cancel"
                && parts[0].len() == 32
                && parts[0].bytes().all(|byte| byte.is_ascii_hexdigit())
        }).unwrap_or(false);
    if !allowed {
        return Err("Invalid local workload request path.".to_string());
    }
    let timeout = if path == "/v1/training/runtime" {
        Duration::from_secs(25)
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

#[tauri::command]
fn get_training_runtime() -> Result<Value, String> {
    workload_request(Method::GET, "/v1/training/runtime", None)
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
            set_compute_policy,
            list_workload_tasks,
            create_matrix_workload,
            cancel_workload_task,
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
