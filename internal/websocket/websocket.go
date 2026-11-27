// Package websocket holds the local in-memory WebSocket hub and chat event protocol.
// Delivery is limited to connections on this process. The hub can mirror connection
// lifecycle into Redis presence for multi-instance online detection, but Redis alone
// cannot push payloads to sockets on another process — that requires future NATS fan-out.
package websocket
