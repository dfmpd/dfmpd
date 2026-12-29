package config

// Player is a public-IPC client launched by the daemon, not a backend RPC plugin.
// No initialization handshake or secret settings are sent to it.
type Player struct {
	ID      string
	Command Command
}
