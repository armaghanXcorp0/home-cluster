#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use reqwest::blocking::Client;
use serde::{Deserialize, Serialize};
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
    let token_path = config_directory()?.join("agent.token");
    let token = fs::read_to_string(&token_path)
        .map_err(|_| "Agent token not found. Start the HomeCluster agent first.".to_string())?
        .trim()
        .to_string();
    if token.len() != 64 || !token.bytes().all(|byte| byte.is_ascii_hexdigit()) {
        return Err("Agent token file is invalid.".to_string());
    }
    let client = Client::builder()
        .timeout(Duration::from_secs(3))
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

fn main() {
    tauri::Builder::default()
        .invoke_handler(tauri::generate_handler![
            agent_health,
            agent_inventory,
            get_cluster,
            create_cluster
        ])
        .run(tauri::generate_context!())
        .expect("failed to run HomeCluster desktop application");
}
