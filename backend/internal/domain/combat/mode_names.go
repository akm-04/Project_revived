package combat

// Simulation classes of a mode whose battle is either simulated by the server
// or already simulated on the player's device.
const (
	SimulationServer       = "SERVER"
	SimulationClientAlways = "CLIENT_ALWAYS"
)

// ModeDisplayName is the registration's player-facing name; an unregistered
// key answers its own key so a caller never prints an empty cell.
func ModeDisplayName(key ModeKey) string {
	if registration, found := LookupMode(key); found && registration.DisplayName != "" {
		return registration.DisplayName
	}
	return string(key)
}

// Simulation answers who runs this mode's battle: SERVER for a server-resolved
// trust, CLIENT_ALWAYS for every trust the player's device already simulates.
func (m ModeRegistration) Simulation() string {
	if m.Trust.ServerResolution() {
		return SimulationServer
	}
	return SimulationClientAlways
}
