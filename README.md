<h1 align="center"><img src="cmd/aegis/web/icon.svg" width="32" height="32" alt=""> Aegis</h1>

<p align="center"><strong>Lightweight, decentralized messaging with end-to-end encryption.</strong></p>
<p align="center"><img src="docs/images/platforms.svg" width="342" alt="Windows x64 · Linux x64 · Go 1.26.6+"></p>
<p align="center">
  <a href="https://github.com/Oreki0504/Aegis-p2p/releases/latest"><strong>Download the latest release</strong></a> · <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a>
</p>

![Two Aegis windows showing both sides of the same chat, with Mia and Leo as local nicknames](docs/images/chat-en.webp)

## Features

- **Quick setup** — Run a single executable, pair with a friend, and start chatting. No account required.
- **End-to-end encryption** — Only you and your contact can read your messages, even when they pass through a relay.
- **Peer-to-peer connections** — Aegis discovers devices on your LAN, prefers direct connections, and supports NAT traversal and relays.
- **Offline delivery** — Contacts automatically receive messages when they reconnect. Use the default encrypted mailbox or host your own.
- **Local storage** — Your device identity, contact nicknames, and chat history stay on your device.
- **Cross-platform** — Available on Windows and Linux in English and Simplified Chinese.

## Tech Stack

| Component | Technology |
| --- | --- |
| Core | Go |
| Networking | libp2p, QUIC, mDNS, DCUtR, Circuit Relay v2 |
| Encryption | Olm (Double Ratchet), Ed25519, X25519 |
| Storage | SQLite |
| Interface | HTML, CSS, JavaScript |
