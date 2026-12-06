import { useState } from "react";
import { invoke } from "@tauri-apps/api/core";

type Screen = "overview" | "create" | "join";
type AgentHealth = { status: string; protocol: string; agent_version: string; server_time_utc: string };
type HostInventory = { hostname: string; operating_system: string; architecture: string; logical_processors: number; collected_at_utc: string };
type ClusterMetadata = { id: string; name: string; controller_id: string; created_at_utc: string };
type ClusterState = { configured: boolean; cluster: ClusterMetadata | null };

function BrandMark() {
  return (
    <div className="brand-mark" aria-hidden="true">
      <span />
      <span />
      <span />
      <span />
    </div>
  );
}

function StatusDot({ tone = "muted" }: { tone?: "muted" | "warning" | "success" }) {
  return <span className={"status-dot status-dot--" + tone} aria-hidden="true" />;
}

function App() {
  const [screen, setScreen] = useState<Screen>("overview");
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

  const checkAgent = async () => {
    setAgentState("checking");
    setAgentError("");
    try {
      const health = await invoke<AgentHealth>("agent_health");
      const inventory = await invoke<HostInventory>("agent_inventory");
      const localCluster = await invoke<ClusterState>("get_cluster");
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

  const openJoin = () => {
    setInviteCode("");
    setScreen("join");
  };

  const goHome = () => setScreen("overview");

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
          <button className="nav-item" disabled title="Device management will be enabled after the node service is connected">
            <span className="nav-icon">▦</span>
            <span>My computers</span>
            <span className="nav-soon">SOON</span>
          </button>
          <button className="nav-item" disabled title="Resource management is planned for a later Phase 1 milestone">
            <span className="nav-icon">◫</span>
            <span>Resources</span>
            <span className="nav-soon">SOON</span>
          </button>
          <button className="nav-item" disabled title="Storage management is planned for a later Phase 1 milestone">
            <span className="nav-icon">▤</span>
            <span>Storage</span>
            <span className="nav-soon">SOON</span>
          </button>
          <button className="nav-item" disabled title="Workloads are not implemented yet">
            <span className="nav-icon">◈</span>
            <span>Workloads</span>
            <span className="nav-soon">SOON</span>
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
            <strong>{screen === "overview" ? "Overview" : screen === "create" ? "Create a cluster" : "Join a cluster"}</strong>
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
                <h2>Your network at a glance</h2>
              </div>
              <div className="not-connected"><StatusDot tone={clusterState?.configured ? "success" : "warning"} /> {clusterState?.configured ? "Cluster ready" : "Cluster not set up"}</div>
            </section>

            <section className="metric-grid" aria-label="Cluster metrics">
              <article className="metric-card">
                <div className="metric-card-top"><span>CONNECTED COMPUTERS</span><span className="metric-icon metric-icon--blue">▦</span></div>
                <strong className="metric-value">{agentState === "connected" ? "1" : "—"}</strong>
                <p>{agentState === "connected" ? "This computer is connected locally" : "Waiting for the node service"}</p>
              </article>
              <article className="metric-card">
                <div className="metric-card-top"><span>AVAILABLE COMPUTE</span><span className="metric-icon metric-icon--violet">⌁</span></div>
                <strong className="metric-value">{agentState === "connected" && agentHost ? agentHost.logical_processors : "—"}</strong>
                <p>{agentState === "connected" ? "Logical processors on this computer" : "Per-device capacity will appear here"}</p>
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
                    <p>{agentState === "connected" ? <>{agentHost?.operating_system} · {agentHost?.architecture} · {agentHost?.logical_processors} logical processors · Agent {agentVersion}</> : agentState === "checking" ? "Checking the local agent using the native desktop connection…" : "The desktop can securely check the local agent. Start the agent service, then check the connection."}</p>
                  </div>
                </div>
                <div className="service-actions"><button className="button button--secondary service-check-button" onClick={() => void checkAgent()} disabled={agentState === "checking"}>{agentState === "checking" ? "Checking…" : "Check agent connection"}</button></div>
                {agentError && <p className="agent-error" role="status">{agentError}</p>}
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
                      <div><strong>Connect the local agent first</strong><p>Return to the overview, start the HomeCluster agent and select “Check agent connection”.</p></div>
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
              <p>Use an invitation from the computer managing the cluster. You will review and approve the connection on both computers.</p>
            </div>
            <div className="flow-card">
              <div className="flow-progress"><span className="flow-progress-active" /><span /><span /><span /></div>
              <div className="flow-card-heading">
                <span className="flow-step-label">DEVICE INVITATION</span>
                <h2>Enter your invitation code</h2>
                <p>Ask the cluster owner to create a one-time invitation for this computer.</p>
              </div>
              <label className="field-label" htmlFor="invite-code">Invitation code</label>
              <input
                id="invite-code"
                className="text-field invite-field"
                value={inviteCode}
                onChange={(event) => setInviteCode(event.target.value.toUpperCase().replace(/[^A-Z0-9-]/g, "").slice(0, 32))}
                maxLength={32}
                placeholder="ENTER-CODE-HERE"
                autoComplete="off"
                spellCheck={false}
              />
              <div className="field-hint">Invitation codes are intended to expire and can only be used once.</div>
              <div className="integration-notice">
                <StatusDot tone="warning" />
                <div><strong>Secure pairing is not connected yet</strong><p>This screen is ready for the pairing flow, but it will not send or accept an invitation until device identity and mutual approval are implemented.</p></div>
              </div>
              <div className="flow-actions">
                <button className="button button--secondary" onClick={goHome}>Cancel</button>
                <button className="button button--disabled" disabled title="Secure pairing is not implemented yet">Connect computer <span>Not available yet</span></button>
              </div>
            </div>
          </div>
        )}
      </main>
    </div>
  );
}

export default App;
