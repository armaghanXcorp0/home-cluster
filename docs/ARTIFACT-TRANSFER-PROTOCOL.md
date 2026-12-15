# Content-addressed artifact transfer protocol

HomeCluster provides a bounded, authenticated artifact store and a desktop workflow for moving dataset, model-weight and checkpoint files between approved cluster members. It is a transport layer for future training orchestration; storing a model does not mean the cluster can train it.

## Safety and limits

- Only approved cluster members with a valid mTLS membership certificate can call peer artifact endpoints.
- Artifact IDs are the lowercase SHA-256 digest of the complete file.
- Files are split into fixed 1 MiB chunks. Each chunk has its own SHA-256 digest in the manifest.
- Maximum artifact size: 1 GiB. Maximum stored data per node: 2 GiB. Maximum manifests per node: 64.
- Allowed artifact kinds are `dataset`, `model` and `checkpoint`; uploading a file does not make it executable.
- Visibility is explicit: `private` can only be read by its owner; `cluster` can be read by approved members of the same cluster.
- Only the original uploading device can add chunks, finalize or delete its artifact.
- Chunk writes are idempotent. An exact retry after interruption is accepted; a conflicting chunk is rejected.
- Finalization re-reads every chunk, verifies its declared size and per-chunk hash, then verifies the full-file SHA-256 and total size.
- Data and manifests are stored under the current user's private HomeCluster configuration directory, not in the repository or on a public interface.

## Peer endpoints

All endpoints are served by the private-interface TLS listener on TCP port 38292 and require the caller's approved member certificate.

| Method | Path | Purpose |
|---|---|---|
| POST | `/v1/controller/artifacts` | Create a manifest (JSON) |
| GET | `/v1/controller/artifacts` | List artifacts visible to the caller |
| GET | `/v1/controller/artifacts/{sha256}` | Read a visible manifest |
| PUT | `/v1/controller/artifacts/{sha256}/chunks/{index}` | Upload one raw 1 MiB-or-smaller chunk |
| GET | `/v1/controller/artifacts/{sha256}/chunks/{index}` | Download a verified chunk after finalization |
| POST | `/v1/controller/artifacts/{sha256}/complete` | Verify and finalize the complete artifact |
| DELETE | `/v1/controller/artifacts/{sha256}` | Delete an artifact owned by the caller |

Manifest JSON fields:

- `sha256`: 64-character lowercase SHA-256 for the complete file.
- `name`: display name only; path separators and control characters are rejected.
- `kind`: `dataset`, `model` or `checkpoint`.
- `visibility`: `private` or `cluster`.
- `size_bytes`: exact file length, 1 byte to 1 GiB.
- `chunk_sha256`: ordered array of SHA-256 digests, one per 1 MiB chunk (the last may be smaller).

## Desktop workflow

The desktop **Artifacts** screen provides a native file picker for dataset/model/checkpoint files, local chunk staging, content hashing, an artifact catalog and publish/sync actions. The agent transfer client uses the approved member identity and pinned TLS connection. Chunk and whole-file hashes are verified before a transfer is considered complete.

The current UI reports local staging/transfer activity as part of the selected action. The protocol supports idempotent retries of already accepted chunks. This is not yet a dedicated transfer-manager experience with a durable queue, pause/resume controls across app restarts, throughput history or per-node transfer benchmarks.

## Retry and integrity flow

A client computes the manifest locally, creates it, PUTs each chunk using its exact `Content-Length`, then calls `complete`. A client recovering from a network interruption can submit the same manifest and repeat accepted chunks: exact retries succeed, conflicting retries fail. Readers fetch a visible manifest and each finalized chunk, then verify each chunk and the full-file SHA-256 again.

Protocol-level retry support must not be confused with a user-facing durable resume manager. After controller restore, the `.hcbak` control-plane backup does not contain artifact bytes; those files must be re-synced from an approved member and verified again.

## Implemented versus outstanding

Implemented:

- Private content-addressed store, manifest validation and fixed chunk sizing.
- Per-chunk and full-file SHA-256 verification.
- Quota enforcement, owner-only writes/deletes and private/cluster visibility.
- Idempotent chunk retries and mTLS peer endpoints.
- Automated store and endpoint tests.
- Desktop native file picker, local staging progress, artifact catalog, publish and sync actions.

Still outstanding:

- A dedicated remote-transfer manager with durable progress, explicit pause/resume and retry controls.
- Transfer throughput benchmarks across Ethernet and Wi-Fi, including interruption/recovery measurements.
- User-configurable artifact cleanup and quota-management controls.
- A controller-side model/dataset registry that validates training manifests and artifact relationships.
- Automatic post-restore re-sync orchestration and end-to-end evidence that every required artifact is present and verified.
- Binding verified dataset/model/tokenizer artifacts to a distributed Transformer runner.

The next training milestone must consume only verified, allow-listed artifacts. It must never load arbitrary pickled Python objects or execute uploaded files.
