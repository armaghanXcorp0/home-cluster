# Tiny Byte-Level Language Model — CPU Reference

## Status and scope

This document describes the experimental CPU training vertical slice in HomeCluster. The Go package at services/node-agent/internal/trainingcore implements the deterministic reference model and data-parallel math. The pairing/workload packages now relay one immutable gradient task per rank to separate opted-in computers over the existing mTLS worker channel, verify every result on the controller, aggregate a completed global step, apply SGD and commit a checkpoint artifact.

This is **not** a production LLM, Transformer or shared-memory distributed runtime. The code path is wired for separate computers, but physical Pop!_OS/Windows LAN execution and performance have not yet been accepted.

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

The RunDataParallelStep helper remains the serial numerical reference. The live distributed path uses NewTinyByteLMGradientBatch to create one immutable task per rank. Each opted-in computer claims one rank through the persistent worker queue and may use multiple local CPU workers for its rank. The controller independently recomputes the worker gradient from that task's model/data payload, accepts only a matching result, sample-weights all ranks and performs one global SGD update. No raw Gloo/NCCL/TCPStore listener is opened.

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

SaveCheckpointArtifact and LoadCheckpointArtifact connect the codec to the existing verified artifact store. The controller now writes a cluster-visible, content-addressed checkpoint after every committed global step and stores its digest with the durable training-run state. On controller restart, the authority state restores run records and queued/in-flight task records; expired worker leases are requeued or failed under the existing retry policy. A missing run record can also be manually reconstructed from a verified checkpoint artifact when the original controller authority key, local artifact store and exact original training text are available. The checkpoint does not recreate a lost controller identity, membership database or pairing state. The encrypted .hcbak backup separately covers the controller control plane, but large artifact bytes must be re-synced.

## Gradient wire format

The trainingcore package includes a bounded binary gradient codec for the later mTLS relay. It uses a versioned HCG1 envelope, a strict JSON metadata header (run ID, global step, model digest, rank, sample count and loss), followed by fixed-shape little-endian float64 tensors. Decoding enforces exact byte length, known header fields, fixed tensor counts, supported rank/sample bounds and finite values. The current payload is comfortably below 128 KiB.

The HCG1 codec is a format prototype and is not the current transport encoding. The live worker queue currently sends bounded JSON gradient results inside the existing authenticated TLS connection; the controller validates the exact run, step, model digest, rank, sample count, tensor shapes and finite values. A future optimization may switch the mTLS relay to HCG1 after compatibility tests.

## Required next integrations

1. Add a fixed, versioned training runner; never accept arbitrary uploaded scripts.
2. Add immutable run specifications pinned to dataset, tokenizer, model and runner digests.
3. Replace the current bounded JSON gradient result with the HCG1 binary codec when measured transport savings justify the extra format/versioning complexity.
4. Add semantic document metadata, deterministic train/validation splitting and a pinned subword tokenizer; the current corpus is still UTF-8 bytes with blank-line document boundaries.
5. Implement a fixed versioned distributed PyTorch/Transformer runner over the mTLS relay, with immutable run manifests and controller-verified tensor contributions.
6. Add a GPU worker executor and compatibility-aware scheduling only after the CPU runner is correct on multiple physical nodes. Model/tensor parallelism remains a separate feature requiring real parameter/layer sharding.
7. Qualify the existing TinyByteLM CPU workflow on physical Pop!_OS/Windows nodes with a documented numeric tolerance before enabling any distributed GPU or model/tensor parallel mode.

## Hardware note

Data parallelism requires every participating worker to hold the complete model replica and its optimizer state. It does not pool RAM. The current reference model is intentionally tiny; model/tensor parallelism is a separate future milestone for models that do not fit on an individual device.


## Multiple source documents

The desktop text field accepts several documents separated by blank lines. Input is validated as UTF-8 and canonicalized: line endings become LF, line breaks inside a paragraph remain ordinary bytes, and independent documents are separated internally by a reserved non-UTF-8 boundary marker. Epoch shuffling includes every valid within-document adjacent-byte sample exactly once and excludes pairs that touch a boundary marker. Checkpoint restore accepts the original text entered in the UI and rebuilds the same canonical corpus before comparing the dataset digest.

This remains a byte-level next-byte model. It does not add semantic document metadata, a train/validation split, a vocabulary/subword tokenizer or a Transformer.
