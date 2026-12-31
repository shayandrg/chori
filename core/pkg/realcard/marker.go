package realcard

// Marker is how a core on Linux reaches the VPN service that marks sockets.
type Marker struct {
	Address string `json:"address"`
	Token   string `json:"token"`
}
