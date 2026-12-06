#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use reqwest::blocking::Client;
use reqwest::Method;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::env;
use std::fs;
use std::path::PathBuf;
use std::time::Duration;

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
    if path != "/v1/join" && path != "/v1/join/status" {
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

fn main() {
    tauri::Builder::default()
        .invoke_handler(tauri::generate_handler![
            agent_health,
            agent_inventory,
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
            discover_devices,
            get_controller_connection_status
        ])
        .run(tauri::generate_context!())
        .expect("failed to run HomeCluster desktop application");
}
