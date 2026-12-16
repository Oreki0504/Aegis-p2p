# Aegis-p2p

English | [Chinese Documentation](README.zh-CN.md)

A peer-to-peer instant messaging application built with Go, featuring end-to-end encryption, direct QUIC peer connections, NAT traversal, relay fallback, and offline message delivery.

## Core Principles

- **No centralized account service**: Each device generates and owns its independent cryptographic identity locally.
- **One device, one identity**: No account sharing or state cloning across devices.
- **Direct P2P whenever possible**: Prefer LAN direct, WAN direct, and NAT hole-punched connections before falling back to relays.
- **End-to-end encryption by default**: Every message is encrypted and authenticated with an Olm Double Ratchet session bound to the peer's device identity.
- **Zero-trust relay and offline mailbox**: Self-hosted infrastructure nodes forward streams and store opaque ciphertexts for offline peers without access to message plaintext.

## Tech Stack

| Component          | Technology                                    |
| ------------------ | --------------------------------------------- |
| Language           | Go 1.26.6 or newer (`CGO_ENABLED=0`)         |
| P2P Networking     | `go-libp2p`                                   |
| Transport          | QUIC (`quic-go`, TLS 1.3 peer authentication) |
| LAN Discovery      | mDNS (`_aegis-chat._udp`)                     |
| WAN Discovery      | Rendezvous observed-endpoint directory        |
| NAT Traversal      | `libp2p` hole punching (DCUtR)                |
| Relay Fallback     | `libp2p` Circuit Relay v2                     |
| Device Identity    | Ed25519                                       |
| Key Agreement      | X25519 one-time prekey bundle + QR capability |
| Session Encryption | Olm Double Ratchet (`mautrix/crypto/goolm`)   |
| Local Storage      | Pure-Go SQLite (`modernc.org/sqlite`, WAL)    |
| Offline Messaging  | Authenticated Relay Mailbox                   |

The application uses library implementations of the cryptographic primitives. Aegis itself has not undergone an independent security audit.

## Architecture

The application is packaged as a single binary supporting two logical roles:

### Client

- Local Ed25519 identity initialization and contact management
- LAN mDNS discovery and WAN rendezvous lookup
- Direct QUIC dialing, NAT hole punching, and Circuit Relay v2 fallback
- One-time PNG QR code pairing and bidirectional Olm identity proof binding
- Transactional Double Ratchet encryption, outbox queueing, and local message persistence
- Interactive JSON CLI and embedded localhost Web UI (available in separate English and Chinese editions)

### Infrastructure (`-serve`)

- **Bootstrap & Rendezvous**: Registers short-lived observed QUIC addresses from authenticated client connections.
- **Circuit Relay v2**: Forwards encrypted streams when direct connections and hole punching fail.
- **Offline Mailbox**: Persists opaque encrypted envelopes for offline recipients until acknowledged or expired.

These services can run on a single self-hosted machine while remaining logically independent.

### Connection Priority

1. Existing active connection or LAN direct QUIC connection.
2. WAN direct QUIC connection via observed Rendezvous endpoint.
3. NAT hole punching upgrade (DCUtR).
4. Circuit Relay v2 fallback (or offline mailbox storage if the recipient is unreachable).

## Getting Started

### Download v1.0.0

Get the [Windows and Linux x86-64 builds](https://github.com/Oreki0504/Aegis-p2p/releases/tag/v1.0.0). On Windows, put the executable in a private, writable folder and double-click it. On Linux, extract the tarball and run `./aegis -desktop` inside its directory, or install the Debian package and open Aegis from the applications menu.

Both peers should use v1.0.0 for new pairings. The pairing handshake changed from the development builds. Keep each device's original database when upgrading.

### Build and Test

No C compiler or Node.js toolchain is required. Build and run tests from the repository root:

```sh
mkdir -p bin
CGO_ENABLED=0 go build -o bin/aegis ./cmd/aegis
go test ./...
```

On Windows:

```powershell
$env:CGO_ENABLED="0"
go build -o bin/aegis.exe ./cmd/aegis
go test ./...
```

To run the optional browser heartbeat regression test with Node.js 18 or later, use `node --test cmd/aegis/web.test.cjs`.

### Local Web Interface (Zero-Config Desktop Launch)

On Windows or desktop systems, simply **double-click the downloaded `.exe`** (or run `bin/aegis` in an interactive terminal without flags):

- Automatically starts Web UI + LAN mDNS discovery (`-web -mdns`) and launches a standalone desktop app window in Edge/Chrome (or your default browser).
- **Multi-instance friendly**: Double-clicking `aegis.exe` multiple times in the same folder automatically acquires an OS lock and assigns `aegis.db`, `aegis-2.db`, `aegis-3.db`, etc., allowing you to test two or more peers side-by-side on one computer without terminal commands.

Use a distinct `-db` file for each running instance. The OS releases the lock on exit. Leave the empty `.lock` file in place. On Linux, `-desktop` defaults to `$XDG_DATA_HOME/aegis` or `~/.local/share/aegis`.

You can also start a node explicitly from the terminal (pass `-no-open` to suppress auto-opening a browser window, or `-cli` to force raw JSON stdin mode):

```sh
bin/aegis -web -mdns -db alice.db
```

The local web server listens on a random port on `127.0.0.1` and passes a 256-bit bearer key via the URL `#fragment`:

- English UI (default on non-Chinese locales): `http://127.0.0.1:<port>/#<token>`
- Chinese UI (auto-selected on Chinese locales): `http://127.0.0.1:<port>/zh#<token>` (click `ZH` / `EN` in the top header bar to switch editions at any time)

Keep the printed link private. Upon loading, the page strips the `#fragment` from the address bar and stores the session token in the current tab's `sessionStorage`. Restarting Aegis invalidates the previous link.

1. Click **Create Invite** to generate a one-time invitation (valid for five minutes, single use). Either click **Save PNG** to send the PNG image, or click **Copy Code** to copy the invitation string over a trusted channel.
2. While both peers are online, your contact clicks **Accept Invite** and either selects the PNG file or pastes the invite code and clicks **Pair**. Use the **+** button in the sidebar to pair additional contacts, and compare full device IDs using the copy buttons.
3. Select a contact and press `Enter` to send or `Shift+Enter` to insert a line break. Status notifications distinguish direct/relayed acknowledgements, offline mailbox custody, and locally queued retries. Click the sync button to manually retry pending deliveries and poll the mailbox.

### Terminal Clients on a Trusted LAN

Start one terminal process per device with distinct private database files:

```sh
bin/aegis -db alice.db -mdns
bin/aegis -db bob.db -mdns
```

1. Each process prints its local Ed25519 peer ID on the first line. Run `peers` to list connected peers.
2. On Alice, run `invite alice.png` and transfer the image to Bob over a trusted channel. The invitation authorizes one device, expires in five minutes, and becomes invalid if replaced or if Alice exits.
3. On Bob, run `pair alice.png`. Verify both device IDs with `id` and `contacts`, then delete the temporary QR image copies.
4. On Bob, run `send ALICE_PEER_ID Hello Alice`. Run `history` on Alice, then reply with `send BOB_PEER_ID Hello Bob`. Run `quit` for an orderly shutdown.

Each CLI command outputs a single-line JSON object containing either `result` or `error`, while operational logs are written to `stderr`. Outgoing messages must fit on a single CLI line and cannot exceed 16 KiB. Network discovery only establishes transport reachability; messages are rejected unless an authenticated Olm session exists.

### Cross-Network Connectivity and Offline Delivery

On a publicly reachable host with an open UDP port, start the self-hosted infrastructure node:

```sh
bin/aegis -serve -db server.db -listen /ip4/0.0.0.0/udp/4200/quic-v1
```

Configure clients with the server's reachable IP address and printed peer ID via `-infra` or the `AEGIS_INFRA` environment variable:

```sh
bin/aegis -db alice.db -infra /ip4/SERVER_IP/udp/4200/quic-v1/p2p/SERVER_ID
```

Pair two clients as described above. On a fresh send, the client queries the recipient's observed QUIC endpoint, attempts a direct dial first, and falls back to the reserved Circuit Relay v2 path if needed. When public candidates exist, `libp2p` coordinates direct hole-punch upgrades via DCUtR.

To test offline delivery: stop Bob, send a message from Alice, and restart Bob with the same database and `-infra` address. Clients automatically retry pending outbox items and poll the mailbox every five seconds (or immediately via `sync`).

- A direct or circuit multiaddress result indicates live recipient acknowledgement.
- A `mailbox` result indicates that the infrastructure node durably stored the encrypted envelope.
- A `queued` result indicates that the ciphertext remains queued locally awaiting network reachability.

The mailbox deletes stored envelopes only after the recipient durably commits and acknowledges them. Repeated deliveries of the exact same `(sender, id, expires, cipher)` tuple are safely acknowledged without advancing the ratchet twice. Expired envelopes are withheld and purged automatically. Use `-ttl 30m` to adjust outgoing message lifetime (between `1s` and `168h`; default `24h`).

## Scope

### Included

- Single-device Ed25519 identity and SQLite persistence
- One-time PNG QR code pairing
- LAN mDNS discovery and WAN Rendezvous discovery
- Direct QUIC transport, NAT hole punching, and Circuit Relay v2 fallback
- One-to-one Double Ratchet end-to-end encrypted text messaging
- Store-and-forward encrypted offline mailbox with retries, deduplication, and TTL expiration
- JSON CLI and embedded localhost Web UI

### Non-Goals

- Multi-device synchronization or account recovery
- Group messaging, voice/video calls, or large file transfers
- Onion/anonymous routing or post-quantum key encapsulation
- Multi-node DHT routing or distributed mailbox replication

## Security and Operational Limits

- **Cryptographic binding**: QUIC authenticates each transport connection using Ed25519 peer IDs. A one-time 256-bit QR token and bidirectional Olm encrypted proofs bind the X25519 prekey exchange to both peer IDs. Sender, recipient, message ID, and expiration timestamp are authenticated inside the Olm payload and cross-checked against outer envelope headers.
- **Local storage protection**: The SQLite database stores device private keys, serialized Olm ratchet states, and readable local message history. Protect the database directory and WAL sidecar files using strict OS file permissions (`0600`) and full-disk encryption. Never clone or roll back a live database file, as reusing stale ratchet states breaks session synchronization.
- **Infrastructure trust model**: Infrastructure nodes never see message plaintext or session keys, but they can observe connection metadata (peer IDs, timestamps, packet sizes) and can delay or drop traffic. Public deployments require external quotas, abuse controls, monitoring, and independent security auditing.
- **Pairing and recovery**. Both devices must be online. If confirmation is interrupted, keep both databases and exchange a fresh invitation in either direction. Aegis retries the original encrypted confirmation when available. Only one pairing can run per device at a time. Large out-of-order message backlogs are bounded by the Olm skipped-key window.
