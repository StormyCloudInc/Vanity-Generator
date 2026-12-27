package ui

import (
	"testing"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/config"
)

// useTempConfig points the config at an empty directory for one test.
func useTempConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)            // macOS
	t.Setenv("XDG_CONFIG_HOME", dir) // Linux
	t.Setenv("AppData", dir)         // Windows
}

func TestSettingsDefaults(t *testing.T) {
	useTempConfig(t)
	got := loadSettings(config.Load(), 8)
	want := settings{network: address.NetworkI2P, cores: 8, useGPU: true, sound: true}
	if got != want {
		t.Errorf("settings without a config = %+v, want %+v", got, want)
	}
}

func TestSettingsSurviveARestart(t *testing.T) {
	const maxCores = 8
	for _, want := range []settings{
		{network: address.NetworkI2P, cores: 8, useGPU: true, sound: true},
		{network: address.NetworkTorV3, match: address.MatchSuffix, cores: 3, useGPU: false, endless: true, sound: false},
		{network: address.NetworkI2P, match: address.MatchContains, cores: 1, useGPU: false, endless: false, sound: true},
		{network: address.NetworkI2P, cores: 8, useGPU: true, sound: true, keysDir: "/Volumes/Stick/my keys"},
		{network: address.NetworkTorV3, cores: 8, useGPU: true, sound: true, autoSave: true},
	} {
		useTempConfig(t)
		cfg := config.Load()
		want.store(cfg, maxCores)
		if err := config.Save(cfg); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings(config.Load(), maxCores); got != want {
			t.Errorf("after a restart the settings are %+v, want %+v", got, want)
		}
	}
}

func TestSettingsKeepTheRest(t *testing.T) {
	useTempConfig(t)
	cfg := config.Load()
	cfg.SkippedVersion = "v9.9.9"
	cfg.WindowWidth = 900
	cfg.Speeds = map[string]float64{"i2p/8/true": 1e9}
	settings{cores: 2}.store(cfg, 8)
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	cfg = config.Load()
	if cfg.SkippedVersion != "v9.9.9" || cfg.WindowWidth != 900 || cfg.Speeds["i2p/8/true"] != 1e9 {
		t.Errorf("storing the settings lost other parts of the config: %+v", cfg)
	}
}

func TestSettingsWithoutGPU(t *testing.T) {
	// A machine without a GPU never offers the choice, so the one the window
	// started with stays; with a GPU the toggle decides
	s := &state{cores: 4, soundEnabled: true}
	for _, started := range []bool{true, false} {
		if got := s.settings(settings{useGPU: started}).useGPU; got != started {
			t.Errorf("without a GPU the choice went from %t to %t", started, got)
		}
	}
	s.gpuAvailable = true
	s.useGPU = true
	if !s.settings(settings{useGPU: false}).useGPU {
		t.Error("with a GPU, turning it on is not remembered")
	}
	s.useGPU = false
	if s.settings(settings{useGPU: true}).useGPU {
		t.Error("with a GPU, turning it off is not remembered")
	}
}

func TestSettingsOnAnotherMachine(t *testing.T) {
	// "Every core" follows the machine, a smaller choice is kept if it fits
	cfg := &config.Config{}
	settings{cores: 8}.store(cfg, 8)
	if got := loadSettings(cfg, 16).cores; got != 16 {
		t.Errorf("every core of 8, moved to 16 cores, is %d", got)
	}
	settings{cores: 6}.store(cfg, 8)
	if got := loadSettings(cfg, 16).cores; got != 6 {
		t.Errorf("6 cores, moved to 16 cores, is %d", got)
	}
	if got := loadSettings(cfg, 4).cores; got != 4 {
		t.Errorf("6 cores, moved to 4 cores, is %d", got)
	}
	for _, bad := range []int{-1, 0, 1 << 20} {
		if got := loadSettings(&config.Config{Cores: bad}, 4).cores; got != 4 {
			t.Errorf("a stored core count of %d gives %d cores", bad, got)
		}
	}
}

func TestCoreSlider(t *testing.T) {
	for maxCores := 1; maxCores <= 512; maxCores++ {
		for cores := 1; cores <= maxCores; cores++ {
			if got := sliderCores(coresSlider(cores, maxCores), maxCores); got != cores {
				t.Fatalf("%d of %d cores comes back from the slider as %d", cores, maxCores, got)
			}
		}
	}
	if got := sliderCores(0, 8); got != 1 {
		t.Errorf("the slider's left end selects %d cores", got)
	}
	if got := sliderCores(1, 8); got != 8 {
		t.Errorf("the slider's right end selects %d of 8 cores", got)
	}
}
