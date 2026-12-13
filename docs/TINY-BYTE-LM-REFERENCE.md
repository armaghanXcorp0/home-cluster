# Tiny Byte-Level Language Model — CPU Reference

## Status and scope

This document describes the first training-math milestone in HomeCluster. The Go package at services/node-agent/internal/trainingcore implements a deterministic CPU reference model and an in-process data-parallel simulation.

This is **not** a production LLM, Transformer, distributed runtime, or proof that training is already running across physical computers. It exists to test dataset partitioning, gradient correctness, stale-model rejection, aggregation and optimizer updates before connecting separate nodes.

## Model definition

- Token representation: each input byte is one token; vocabulary size is fixed at 256. UTF-8 text is therefore represented as its encoded bytes.
- Context: one previous byte predicts the next byte.
- Network: a 16-dimensional token embedding followed by a linear 256-way softmax output layer.
- Parameters: 4,096 embedding values, 4,096 output weights and 256 output biases (8,448 total).
- Objective: mean next-byte cross-entropy.
- Optimizer: one SGD update after all rank gradients for the global step have been accepted.
- Reproducibility: model initialization is seeded; the model digest uses a canonical little-endian representation of the architecture and parameters.

The short context and small parameter count make this suitable for protocol and gradient tests, not meaningful language generation.

## Data-parallel reference flow

For a byte sequence containing N bytes there are N-1 next-byte prediction samples. ShardTokens partitions those adjacent pairs across ranks. A shard receives the first context byte for its range plus its target bytes; the boundary context byte is repeated between adjacent shards, but no prediction pair is lost or duplicated.

Each worker computes a mean gradient against the same model digest and reports its run ID, global step, rank, sample count and loss. The aggregator requires exactly one gradient from every rank and rejects:

- a different run ID, global step or model digest;
- duplicate, missing or out-of-range ranks;
- an invalid sample count or model tensor shape;
- NaN or infinite loss/gradient values.

Gradients are combined by sample count rather than by an unweighted average of workers. The optimizer applies the aggregated gradient once and clips its global L2 norm. A new step is calculated only after the model has changed and received a new digest.

The current RunDataParallelStep helper executes this flow sequentially inside one process. It is intentionally the numerical reference for a later worker-to-controller implementation; it does not open sockets or call the existing CPU matrix-multiply task API.

## Bounds

- Dataset bytes per step: at most 16 KiB per local training step, limiting CPU work on older nodes.
- Worker ranks: 1–64.
- Fixed model architecture and fixed tensor shapes; no user-provided code or tensor names.
- Non-finite model values, gradients and optimizer results are rejected.
- No automatic Python/PyTorch installation and no GPU execution are included in this package.

## Automated proof

Run these commands from services/node-agent:

    go test -race ./internal/trainingcore
    go test -race ./...
    go vet ./...

The tests cover deterministic initialization and model digests, exact adjacent-pair coverage across shards, single-rank versus four-rank numerical equivalence for one update, falling loss on a tiny repeated corpus, and rejection of duplicate/stale/non-finite gradients and stale-model optimizer updates.

Passing these tests proves only the in-process reference math. It does not prove multi-PC transport, crash recovery, Windows/PyTorch compatibility, GPU support or performance scaling.

## Checkpoint codec

The trainingcore package also defines a bounded, versioned checkpoint envelope. EncodeCheckpoint and DecodeCheckpoint validate the model digest, dataset and tokenizer digests, runner version, committed step, rank count, data cursor and SGD settings. The payload has its own SHA-256 and unknown JSON fields are rejected.

SaveCheckpointArtifact and LoadCheckpointArtifact connect the codec to the existing verified artifact store. They save a private or cluster-visible checkpoint artifact and re-verify chunk hashes, whole-file digest and checkpoint envelope on read-back. Automatic committed-step writes, interrupted coordinator restoration and worker-state replay remain future work.

## Gradient wire format

The trainingcore package includes a bounded binary gradient codec for the later mTLS relay. It uses a versioned HCG1 envelope, a strict JSON metadata header (run ID, global step, model digest, rank, sample count and loss), followed by fixed-shape little-endian float64 tensors. Decoding enforces exact byte length, known header fields, fixed tensor counts, supported rank/sample bounds and finite values. The current payload is comfortably below 128 KiB.

This codec is transport-ready data formatting only. No controller endpoint or separate-computer gradient exchange is wired in yet.

## Required next integrations

1. Add a fixed, versioned training runner; never accept arbitrary uploaded scripts.
2. Add immutable run specifications pinned to dataset, tokenizer, model and runner digests.
3. Carry gradients over the existing authenticated mTLS member transport with bounded binary serialization and per-rank leases.
4. Connect the verified checkpoint codec to artifact storage, persist each committed global step atomically, and restore the coordinator and worker cursors after interruption.
5. Prove two physical nodes match this reference within a documented numeric tolerance before enabling GPU or model/tensor parallel modes.

## Hardware note

Data parallelism requires every participating worker to hold the complete model replica and its optimizer state. It does not pool RAM. The current reference model is intentionally tiny; model/tensor parallelism is a separate future milestone for models that do not fit on an individual device.
