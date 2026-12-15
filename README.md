# Aegis-p2p

A peer-to-peer instant messaging application built with Go, featuring end-to-end encryption, direct peer connections, NAT traversal, relay fallback, and offline message delivery.

## Running the MVP

The CLI and local web interface use Go 1.26.8 with CGO and a C compiler for SQLite. Build from this directory.

```sh
mkdir -p bin
go build -o bin/aegis ./cmd/aegis
go test ./...
```

### Local web interface

Run the client on each device on a trusted LAN, using a different database on each.

```sh
bin/aegis -web -mdns -db alice.db
```

Open the complete URL printed in the terminal **on the same device**. The web server listens on a random port on 127.0.0.1. The URL grants access to this device's messages and controls. Keep it private. The page removes the fragment and keeps the session key in the current tab's session storage. Restarting Aegis invalidates the link. Press Ctrl+C to stop the client.

1. Choose **生成邀请码** and save the QR image. Transfer only that image to your friend over a trusted channel. It expires in five minutes and can be used once.
2. Your friend selects **导入二维码** and chooses the PNG while both peers are online. Use the **+** button for additional contacts. Compare the full device IDs using the copy buttons.
3. Select a contact and press Enter to send or Shift+Enter for a line break. The interface distinguishes received acknowledgements, mailbox storage and messages queued locally. The sync button retries pending messages and checks the mailbox.

The Chinese interface is embedded in the Go binary. No Node.js or separate frontend server is required. Rebuild after editing files in `cmd/aegis/web/`. Use `-infra` for cross-network and offline delivery as described below. The infrastructure process uses `-serve` separately. Run only one client per database.

### Terminal clients on a trusted LAN

Start one terminal per device. Use a different private database for each device. Both processes must be online for pairing.

```sh
bin/aegis -db alice.db -mdns
bin/aegis -db bob.db -mdns
```

1. Each process prints its Ed25519 peer ID. Run `peers` to see connected peers.
2. On Alice run `invite alice.png`. Show this image to Bob over a trusted channel. It authorizes one device, expires in five minutes and becomes invalid when replaced or when Alice exits.
3. On Bob run `pair alice.png` with the path to his copy of the QR image. The CLI reads PNG files. Verify both device IDs with `id` and `contacts` and discard the QR copies.
4. On Bob run `send ALICE_PEER_ID Hello Alice`, substituting the ID printed by Alice. Run `history` on Alice, then reply with `send BOB_PEER_ID Hello Bob`. Run `quit` for an orderly shutdown. Reuse the same database on restart.

The first output line is the local peer ID. Each subsequent command returns a JSON object with a result or an error. Logs go to stderr. Text must fit in one line and at most 16 KiB. Discovery only establishes connectivity. A peer needs an authenticated Olm session before it can exchange messages.

### Across networks and offline delivery

On a reachable node with an open UDP port run the following command.

```sh
bin/aegis -serve -db server.db -listen /ip4/0.0.0.0/udp/4200/quic-v1
```

Configure both clients with the server's reachable IP address and the printed server ID. Replace the placeholders below. You can set `AEGIS_INFRA` as the default or pass `-infra` per client. No public operator is bundled. The self-hosted service provides bootstrap, a short-lived rendezvous directory, Circuit Relay v2 and an encrypted mailbox.

```sh
bin/aegis -db alice.db -infra /ip4/SERVER_IP/udp/4200/quic-v1/p2p/SERVER_ID
```

Pair as above. Existing connections are reused. For a fresh connection the client looks up the observed QUIC address, tries a direct dial, then falls back to the reserved circuit. libp2p can coordinate a direct upgrade using DCUtR when public candidates exist. The returned address for a live send shows the route that acknowledged the message.

Stop Bob, send from Alice, then restart Bob using the same database and infrastructure. Run `sync` and `history` on Bob. Clients also retry and poll every five seconds. A `queued` result means the original ciphertext is pending locally. A `mailbox` result means the server acknowledged storage. Recipient delivery is verified by the recipient's history. The mailbox deletes acknowledged messages only after the receiving client has durably handled them. A repeated ciphertext with the same sender and ID is safe to acknowledge. Expired envelopes are excluded from delivery. Use `-ttl 30m` to change the default 24-hour lifetime within 1 second to 7 days.

### Security and operational limits

- QUIC authenticates each libp2p connection. A one-time QR capability and the authenticated peer IDs bind the X25519 prekey exchange to both devices. The Go Olm implementation in mautrix handles the Double Ratchet. The authenticated payload includes sender, recipient, ID and expiry.
- The SQLite database contains device secrets, ratchet state and readable local history. Protect its directory and sidecar files with private permissions and disk encryption. Avoid cloning or rolling back a live identity. Expiry governs delivery and leaves local history intact.
- The server sees routing metadata and can delay or drop traffic. Run this MVP with trusted participants. Public deployment would need abuse controls, quotas, service monitoring and independent security review.
- The CLI accepts one device per identity. An interrupted initial confirmation can leave only one side paired. There is no account recovery or multi-device synchronization. Large out-of-order backlogs are subject to the Olm skipped-key window.
- `go test -race ./...` exercises the packages with the Go race detector. Automated network tests use local QUIC peers. Testing multicast and real routing requires a suitable separate network.

## Goals

Build a simple, reliable, and secure P2P messaging application.

Core principles:

- No mandatory centralized account service.
- One device, one identity.
- Direct P2P communication whenever possible.
- Relay as a fallback for unreachable peers.
- Offline messages delivered through relay mailboxes.
- End-to-end encryption by default.
- Public infrastructure with support for self-hosted nodes.

## Tech Stack

| Component          | Technology           |
| ------------------ | -------------------- |
| Language           | Go                   |
| P2P Networking     | libp2p               |
| Transport          | QUIC                 |
| LAN Discovery      | mDNS                 |
| WAN Discovery      | Rendezvous           |
| NAT Traversal      | libp2p NAT traversal |
| Relay              | libp2p Circuit Relay |
| Identity           | Ed25519              |
| Key Exchange       | X25519               |
| Message Encryption | Double Ratchet       |
| Local Storage      | SQLite               |
| Offline Messaging  | Relay Mailbox        |

Cryptographic implementations should use established, audited libraries. No custom cryptographic algorithms.

## Architecture

The application consists of two main parts.

### Client

- Identity and contact management
- Peer discovery
- Connection management
- End-to-end encryption
- Messaging
- Local message storage

### Infrastructure

- Bootstrap: Help peers join the network.
- Rendezvous: Help peers discover each other.
- Relay: Forward traffic when direct connections fail.
- Mailbox: Store encrypted messages for offline recipients.

These services may run on the same machine but remain logically independent.

## MVP Scope

### Included

- One device per identity.
- QR code friend pairing.
- LAN peer discovery.
- WAN peer discovery.
- Direct P2P connections.
- NAT traversal.
- Relay fallback.
- One-to-one text messaging.
- End-to-end encryption.
- Offline message delivery.
- Local message persistence.

Initial pairing requires both peers to be online. Once a secure session is established, messages can be delivered while the recipient is offline.

### Out of Scope

Not part of the initial MVP:

- Multi-device synchronization.
- Group messaging.
- Voice and video calls.
- File transfer.
- Anonymous networking.
- Complex account recovery.
- Post-quantum cryptography.
- Distributed mailbox replication.
- A full DHT implementation.

Features should only be added when there is a concrete need.

## Network Strategy

Use a hybrid infrastructure model.

- Provide default public infrastructure for easy onboarding.
- Allow users to configure alternative infrastructure.
- Support self-hosted rendezvous and relay nodes.
- Prefer direct connections over relaying.
- Never trust infrastructure nodes with message plaintext.

The initial version uses a simple rendezvous service instead of implementing a full DHT. DHT can be introduced later if actual requirements justify it.

Connection priority:

1. LAN direct connection.
2. WAN direct connection.
3. NAT hole punching.
4. Relay fallback.

## Development Roadmap

### Phase 1 — Peer Connectivity

- Initialize the Go project.
- Create libp2p hosts.
- Implement mDNS discovery.
- Establish QUIC connections.
- Exchange basic text messages.

**Acceptance:** Two real devices can discover each other and communicate over a LAN.

### Phase 2 — Secure Messaging

- Implement device identity.
- Implement QR code pairing.
- Add peer authentication.
- Establish E2EE sessions.
- Implement Double Ratchet messaging.
- Add local persistence.

**Acceptance:** Two devices can exchange authenticated, end-to-end encrypted messages.

### Phase 3 — Cross-Network Connectivity

- Add rendezvous discovery.
- Enable NAT traversal.
- Integrate relay fallback.
- Handle connection failures and reconnections.

**Acceptance:** Devices on different networks can communicate.

### Phase 4 — Offline Messaging

- Implement relay mailboxes.
- Store encrypted messages persistently.
- Add acknowledgements and retries.
- Implement message deduplication.
- Add message expiration.

**Acceptance:** A sender can deliver a message to an offline recipient. The recipient receives and decrypts it after reconnecting.

## Development Principles

- Keep the implementation simple.
- Prefer mature libraries over reinventing infrastructure.
- Avoid premature abstractions.
- Do not implement features without a concrete requirement.
- Test with real devices and real network conditions.
- Every development phase must have a verifiable acceptance criterion.

**Start small. Make two peers communicate first. Build the rest incrementally.**
