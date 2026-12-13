# Content-addressed artifact transfer protocol

This milestone adds a bounded, resumable storage and peer-transfer workflow for dataset, model-weight and checkpoint files. The desktop Artifacts screen imports files through a native picker, stages them in bounded chunks, and exposes publish-to-controller and download-and-verify actions. It is a transport foundation for future training orchestration, not a distributed training engine.

## Safety and limits

- Only approved cluster members with a valid mTLS membership certificate can call the peer artifact endpoints.
- Artifact IDs are the lowercase SHA-256 digest of the entire file.
- Files are split into fixed 1 MiB chunks. Every chunk has its own SHA-256 digest in the manifest.
- Maximum artifact size: 1 GiB. Maximum stored data per node: 2 GiB. Maximum manifests per node: 64.
- Allowed artifact kinds are `dataset`, `model` and `checkpoint`. Arbitrary executable files are not accepted as a workload.
- Visibility is explicit: `private` can only be read by its owner; `cluster` can be read by approved members of the same cluster.
- Only the original uploading device can add chunks, finalize or delete its artifact.
- Chunk writes are idempotent. An interrupted upload can retry the same chunks; a conflicting chunk is rejected.
- Finalization re-reads every chunk, verifies its declared size and per-chunk hash, then verifies the full-file SHA-256 and total size.
- Data and manifests are stored under the current user's private HomeCluster configuration directory. They are not stored in the repository or exposed on public interfaces.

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

A client computes the manifest locally, creates it, PUTs each chunk using its exact `Content-Length`, then calls `complete`. To resume after a network interruption, it can submit the same manifest and repeat already accepted chunks. An exact retry succeeds; a conflicting retry fails.

## Example flow

The following is protocol-level pseudocode; callers must use the membership certificate and the controller's pinned certificate identity through the bundled agent, not disable TLS checks.

```text
1. Compute whole-file SHA-256 and each 1 MiB chunk SHA-256.
2. POST /v1/controller/artifacts with the manifest JSON.
3. PUT /v1/controller/artifacts/{sha256}/chunks/0 with raw bytes.
4. Repeat PUT for every remaining chunk.
5. POST /v1/controller/artifacts/{sha256}/complete.
6. A reader GETs the visible manifest and downloads chunks.
7. Reader verifies every chunk and the full-file SHA-256 again.
```

## Implemented versus still outstanding

Implemented in this milestone: private content-addressed store, manifest validation, fixed chunk sizing, per-chunk and full-file verification, quota enforcement, owner-only writes/deletes, private/cluster visibility, idempotent retries, mTLS peer routes and automated store/endpoint tests.

Not yet implemented: desktop UI for picking files and showing progress, the bundled agent's automatic upload/download client, transfer resume UI, storage cleanup settings, a controller-side model registry, or distributed LLM training. The next integration step is to connect the desktop file picker to local staging and have the node agent move verified chunks over its pinned mTLS client. Training must not consume a model artifact until transfer verification succeeds.
