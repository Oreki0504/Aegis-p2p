<h1 align="center"><img src="cmd/aegis/web/icon.svg" width="32" height="32" alt=""> Aegis</h1>

<p align="center"><strong>轻量、去中心化的端到端加密即时通讯工具。</strong></p>
<p align="center"><img src="docs/images/platforms.svg" width="342" alt="Windows x64 · Linux x64 · Go 1.26.6+"></p>
<p align="center">
  <a href="https://github.com/Oreki0504/Aegis-p2p/releases/latest"><strong>下载最新版本</strong></a> · <a href="README.md">English</a> · <strong>简体中文</strong>
</p>

![两个 Aegis 窗口并排显示同一段对话，双方分别给好友备注为林夏和阿澈](docs/images/chat-zh.webp)

## 特性

- **开箱即用** — 无需注册，单文件运行，配对即可聊天。
- **端到端加密** — 即使消息经过中继服务器，也只有聊天双方能够读取内容。
- **点对点通信** — 自动发现局域网设备，支持 NAT Traversal 和 Relay，优先建立直连。
- **离线消息** — 使用默认或自托管的加密信箱，好友上线后自动收取消息。
- **本地优先** — 设备身份、联系人备注和聊天记录均保存在本机。
- **跨平台** — 支持 Windows 和 Linux，提供中英文界面。

## 技术栈

| 模块 | 技术 |
| --- | --- |
| 核心 | Go |
| 网络 | libp2p、QUIC、mDNS、DCUtR、Circuit Relay v2 |
| 加密 | Olm (Double Ratchet)、Ed25519、X25519 |
| 存储 | SQLite |
| 界面 | HTML、CSS、JavaScript |
