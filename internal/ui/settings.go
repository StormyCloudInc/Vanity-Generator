package ui

import (
	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/config"
)

// settings are the choices the window remembers from one run to the next.
type settings struct {
	network  address.Network
	match    address.MatchMode
	cores    int
	useGPU   bool
	endless  bool
	sound    bool
	autoSave bool   // save keys as soon as they are found
	keysDir  string // folder keys are saved in; "" means the default one
}

// loadSettings reads the remembered choices from the config. Anything that is
// not stored, or that this machine cannot do, gets its default.
func loadSettings(cfg *config.Config, maxCores int) settings {
	set := settings{
		network:  address.ParseNetwork(cfg.Network),
		match:    address.ParseMatchMode(cfg.Match),
		cores:    maxCores,
		useGPU:   cfg.GPUEnabled == nil || *cfg.GPUEnabled,
		endless:  cfg.Endless,
		sound:    cfg.Sound == nil || *cfg.Sound,
		autoSave: cfg.AutoSave,
		keysDir:  cfg.KeysDir,
	}
	if cfg.Cores >= 1 && cfg.Cores < maxCores {
		set.cores = cfg.Cores
	}
	return set
}

// store writes the choices into the config.
func (set settings) store(cfg *config.Config, maxCores int) {
	cfg.Network = set.network.String()
	cfg.Match = set.match.String()
	cfg.Cores = set.cores
	if set.cores >= maxCores {
		cfg.Cores = 0 // every core, however many the machine has
	}
	cfg.GPUEnabled = &set.useGPU
	cfg.Endless = set.endless
	cfg.Sound = &set.sound
	cfg.AutoSave = set.autoSave
	cfg.KeysDir = set.keysDir
}

// settings returns the choices as they are now. last is what the window
// started with: without a GPU the choice to use one is never offered, so it
// stays as it was.
func (s *state) settings(last settings) settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := settings{
		network:  s.network,
		match:    s.matchMode,
		cores:    s.cores,
		useGPU:   s.useGPU,
		endless:  s.endless,
		sound:    s.soundEnabled,
		autoSave: s.autoSave,
		keysDir:  s.keysDir,
	}
	if !s.gpuAvailable {
		set.useGPU = last.useGPU
	}
	return set
}
