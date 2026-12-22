package platform

import "context"

// FanMedalChecker validates a user using only the source platform context.
type FanMedalChecker = interface {
	Check(context.Context, int, int) (bool, int, error)
}

// SimulatorEventCapability describes an event faithfully supported by a platform.
type SimulatorEventCapability struct {
	Type string `json:"type"`
	Label string `json:"label"`
}

type PlatformCapabilities struct {
	SimulatorEvents []SimulatorEventCapability `json:"simulator_events"`
}

type CapabilitiesProvider interface {
	Capabilities() PlatformCapabilities
}

type PlatformInfoProvider interface {
	DisplayName() string
	RoomIdentifier() string
}

// Adapter represents one live-stream platform connection.
// Implementations must make Connect and Disconnect safe to call after a
// previous failed operation; credentials and platform-specific details stay
// inside the adapter.
type Adapter interface {
	ID() string
	Connect(context.Context) error
	Disconnect(context.Context) error
}


// ConnectionFailureReporter is implemented by adapters that can detect an
// unexpected end of an established connection. The callback must not be used
// for an intentional Disconnect.
type ConnectionFailureReporter interface {
	SetConnectionFailureHandler(func(error))
}

// LiveStatusProvider exposes the latest platform-reported broadcast state.
type LiveStatusProvider interface {
	LiveStatus() string
}

// LiveStatusChangeReporter lets the manager publish asynchronous broadcast-state changes.
type LiveStatusChangeReporter interface {
	SetLiveStatusChangeHandler(func())
}
