# Changelog

## Unreleased

- Stopping a `Continuous` broadcast while it calls pods keeps the record of the pods it reached, so they get the revert. Once stopped, deleted or expired, it calls no more pods, also during its first pass.
- A broadcast that is no longer allowed after a controller restart cut it short keeps its results: `Once` ends `Failed`, and `Continuous` reverts.
- An `execution.timeout` or `execution.backoff` that isn't a valid duration is refused at creation, and a path no request can be built from is rejected.
- A response whose body breaks off keeps its status code, instead of counting as a failed connection that is retried. The controller holds only the 256 bytes of each response that it keeps in memory.
- A policy's `defaultDuration` applies even above 1h.
- A `Once` broadcast that the controller resumes reads its latest status first, so it doesn't call pods again that it already reached.
- `--for` with zero or a negative duration is refused, instead of running once, and an unknown `-o` on `wait` and `stop` is refused before the Broadcast is read or stopped.
- With `--for`, `-H` headers are also sent with the revert.
- Direct mode works with a role that grants `pods/proxy` only on named pods, listed as `POD:PORT` or `https:POD:PORT`.
- `wait`, `stop` and controller mode print the controller's message. A broadcast the controller couldn't finish lists the pods it reached and exits with 2, where before it could exit with 0.

## 0.1.2

- Built with Go 1.27.4.
- Install with krew: `kubectl krew install broadcast`.

## 0.1.1

- `stop` and `wait` say so when the Broadcast API isn't installed.
- A failed Broadcast's Event has the type `Warning`, and its no-port message names `--port`.

## 0.1.0

First public release.

- `kubectl broadcast`: one HTTP request to every ready pod of a Service, Deployment, StatefulSet, DaemonSet, ReplicaSet or label selector, through the API server's pod proxy with your own credentials. Table, JSON and YAML output (schema v1), exit codes for scripts, `--dry-run`, retries, and Spring Boot Actuator presets.
- An optional controller that runs `Broadcast` objects (API `broadcast.prabhash.net/v1alpha1`): from CI through the Kubernetes API, `Continuous` mode that also reaches pods started later and reverts at the end, and per-namespace `BroadcastPolicy` rules.
- Plugin binaries for Linux, macOS and Windows on amd64 and arm64; a controller image for linux/amd64 and linux/arm64, with an SBOM; build attestations for both.
