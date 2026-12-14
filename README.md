# Aegis-p2p

A peer-to-peer instant messaging application built with Go, featuring end-to-end encryption, direct peer connections, NAT traversal, relay fallback, and offline message delivery.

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
