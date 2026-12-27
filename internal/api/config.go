package api

import (
	_ "embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"

	"github.com/pelletier/go-toml/v2"
)

var ConfigDir string

//go:embed config.toml
var defaultConfig []byte
var AppConfig Config

//go:embed credentials.toml
var defaultServerConfig []byte
var AppServerConfig ServerConfig

type Config struct {
	App      App      `toml:"app"`
	Theme    Theme    `toml:"theme" comment:"Format: ['Light color', 'Dark color']"`
	Filters  Filters  `toml:"filters"`
	Cache    Cache    `toml:"cache"`
	Keybinds Keybinds `toml:"keybinds"`
	Columns  Columns  `toml:"columns"`
}

type ServerConfig struct {
	Server   Server   `toml:"server"`
	Security Security `toml:"security"`
}

type Server struct {
	URL           string `toml:"url"`
	AuthMethod    string `toml:"auth_method" comment:"Options: 'plaintext', 'hashed', 'api_key'"`
	Username      string `toml:"username"`
	Password      string `toml:"password" comment:"Required if auth_method = 'plaintext'"`
	PasswordToken string `toml:"password_token" comment:"Required if auth_method = 'hashed'"`
	PasswordSalt  string `toml:"password_salt" comment:"Required if auth_method = 'hashed'"`
	ApiKey        string `toml:"api_key" comment:"Required if auth_method = 'api_key'"`
}

type Security struct {
	RedactCredentialsInLogs bool `toml:"redact_credentials_in_logs"`
}

type App struct {
	ReplayGain      string `toml:"replaygain" comment:"Type of replaygain: 'track', 'album', 'no' https://mpv.io/manual/stable/#options-replaygain"`
	GaplessPlayBack string `toml:"gapless_playback" comment:"Type of gapless playback: 'yes', 'no', 'weak' https://mpv.io/manual/stable/#options-gapless-audio"`
	Notifications   bool   `toml:"desktop_notifications"`
	DiscordRPC      bool   `toml:"discord_rich_presence"`
	MouseSupport    bool   `toml:"mouse_support"`
	Volume          int    `toml:"default_volume" comment:"0-100 for a preset initial volume, -1 to disable"`
}

type Theme struct {
	DisplayAlbumArt bool     `toml:"display_album_art"`
	Subtle          []string `toml:"subtle"`
	Highlight       []string `toml:"highlight"`
	Special         []string `toml:"special"`
	Filtered        []string `toml:"filtered"`
}

type Cache struct {
	CoverArt CacheCoverArt `toml:"cover_art"`
	Lyrics   CacheLyrics   `toml:"lyrics"`
}

type CacheCoverArt struct {
	Enabled   bool   `toml:"enabled"`
	Dir       string `toml:"dir" comment:"Empty uses the user cache directory"`
	MaxSizeMB int    `toml:"max_size_mb" comment:"Upper bound for cached cover art on disk, 0 disables the disk cache"`
}

type CacheLyrics struct {
	Enabled   bool   `toml:"enabled"`
	Dir       string `toml:"dir" comment:"Empty uses the user cache directory"`
	MaxSizeMB int    `toml:"max_size_mb" comment:"Upper bound for cached lyrics on disk, 0 disables the disk cache"`
}

type Filters struct {
	Titles           []string `toml:"titles" comment:"Exclude songs with titles containing these strings"`
	Artists          []string `toml:"artists" comment:"Exclude songs by these artists"`
	AlbumArtists     []string `toml:"album_artists" comment:"Exclude songs by these album artists"`
	MinDuration      int      `toml:"min_duration" comment:"Exclude songs with a duration shorter than or equal to this length (in seconds), 0 to disable"`
	Genres           []string `toml:"genres" comment:"Exclude songs belonging to these genres"`
	Notes            []string `toml:"notes" comment:"Exclude songs with comments/notes containing these strings"`
	Paths            []string `toml:"paths" comment:"Exclude songs whose file path contains these strings"`
	MaxPlayCount     int      `toml:"max_play_count" comment:"Exclude songs with a play count less than or equal to this number, 0 to disable"`
	ExcludeFavorites bool     `toml:"exclude_favorites" comment:"Set to true to exclude songs that are marked as a favorite/starred"`
	MaxRating        int      `toml:"max_rating" comment:"Exclude songs with a rating less than or equal to this number (1-5), 0 to disable"`
}

type Columns struct {
	Songs  SongColumn   `toml:"songs"`
	Albums AlbumColumn  `toml:"albums"`
	Artist ArtistColumn `toml:"artists"`
}

type SongColumn struct {
	ShowTrackNumber bool `toml:"track_number"`
	ShowTitle       bool `toml:"title"`
	ShowArtist      bool `toml:"artist"`
	ShowAlbum       bool `toml:"album"`
	ShowYear        bool `toml:"year"`
	ShowGenre       bool `toml:"genre"`
	ShowRating      bool `toml:"rating"`
	ShowPlayCount   bool `toml:"play_count"`
	ShowDuration    bool `toml:"duration"`
}

type AlbumColumn struct {
	ShowName      bool `toml:"name"`
	ShowArtists   bool `toml:"artist"`
	ShowSongcount bool `toml:"song_count"`
	ShowYear      bool `toml:"year"`
	ShowGenre     bool `toml:"genre"`
	ShowRating    bool `toml:"rating"`
	ShowDuration  bool `toml:"duration"`
}

type ArtistColumn struct {
	ShowName       bool `toml:"name"`
	ShowAlbumCount bool `toml:"album_count"`
	ShowRating     bool `toml:"rating"`
}

type Keybinds struct {
	Global     GlobalKeybinds     `toml:"global"`
	Navigation NavigationKeybinds `toml:"navigation"`
	Search     SearchKeybinds     `toml:"search"`
	Library    LibraryKeybinds    `toml:"library"`
	Media      MediaKeybinds      `toml:"media"`
	Queue      QueueKeybinds      `toml:"queue"`
	Favorites  FavoriteKeybinds   `toml:"favorites"`
	Other      OtherKeybinds      `toml:"other"`
}

type GlobalKeybinds struct {
	CycleFocusNext []string `toml:"cycle_focus_next"`
	CycleFocusPrev []string `toml:"cycle_focus_prev"`
	Back           []string `toml:"back"`
	Help           []string `toml:"help"`
	Quit           []string `toml:"quit"`
	HardQuit       []string `toml:"hard_quit"`
}

type NavigationKeybinds struct {
	Up              []string `toml:"up"`
	Down            []string `toml:"down"`
	Top             []string `toml:"top"`
	Bottom          []string `toml:"bottom"`
	Select          []string `toml:"select"`
	ToggleSelection []string `toml:"toggle_selection"`
	PlayShuffled    []string `toml:"play_shuffled"`
	GoPageUp        []string `toml:"go_page_up"`
	GoPageDown      []string `toml:"go_page_down"`
	GoHalfPageUp    []string `toml:"go_half_page_up"`
	GoHalfPageDown  []string `toml:"go_half_page_down"`
}

type SearchKeybinds struct {
	FocusSearch []string `toml:"focus_search"`
	FilterNext  []string `toml:"filter_next"`
	FilterPrev  []string `toml:"filter_prev"`
}

type LibraryKeybinds struct {
	AddToPlaylist       []string `toml:"add_to_playlist"`
	AddRating           []string `toml:"add_rating"`
	GoToAlbum           []string `toml:"go_to_album"`
	GoToArtist          []string `toml:"go_to_artist"`
	Rate0               []string `toml:"rate_0"`
	Rate1               []string `toml:"rate_1"`
	Rate2               []string `toml:"rate_2"`
	Rate3               []string `toml:"rate_3"`
	Rate4               []string `toml:"rate_4"`
	Rate5               []string `toml:"rate_5"`
	SortPlaylistSongs   []string `toml:"sort_playlist_songs"`
	ToggleSortDirection []string `toml:"toggle_sort_direction"`
}

type MediaKeybinds struct {
	PlayPause         []string `toml:"play_pause"`
	Next              []string `toml:"next"`
	Prev              []string `toml:"prev"`
	Shuffle           []string `toml:"shuffle"`
	Loop              []string `toml:"loop"`
	Restart           []string `toml:"restart"`
	Rewind            []string `toml:"rewind"`
	Forward           []string `toml:"forward"`
	VolumeUp          []string `toml:"volume_up"`
	VolumeDown        []string `toml:"volume_down"`
	ToggleMediaPlayer []string `toml:"toggle_media_player"`
	StartRadio        []string `toml:"start_radio"`
	ListenHere        []string `toml:"listen_here"`
}

type QueueKeybinds struct {
	ToggleQueueView []string `toml:"toggle_queue_view"`
	QueueNext       []string `toml:"queue_next"`
	QueueLast       []string `toml:"queue_last"`
	RemoveFromQueue []string `toml:"remove_from_queue"`
	ClearQueue      []string `toml:"clear_queue"`
	MoveUp          []string `toml:"move_up"`
	MoveDown        []string `toml:"move_down"`
}

type FavoriteKeybinds struct {
	ToggleFavorite []string `toml:"toggle_favorite"`
	ViewFavorites  []string `toml:"view_favorites"`
}

type OtherKeybinds struct {
	ToggleNotifications []string `toml:"toggle_notifications"`
	CreateShareLink     []string `toml:"create_share_link"`
}

func createDefaultConfig(path string, content []byte, label string, permissions os.FileMode) error {
	// Create config dir
	dir := filepath.Dir(path)
	err := os.MkdirAll(dir, 0755)
	if err != nil {
		return err
	}

	// Write Default config
	if err := os.WriteFile(path, content, permissions); err != nil {
		return err
	}

	log.Printf("[CONFIG] Created default %s config file at %s", label, path)
	return nil
}

func LoadConfig(configDir string) error {
	ConfigDir = configDir

	// Get config paths
	configPath := filepath.Join(ConfigDir, "config.toml")
	if configPath == "" {
		return fmt.Errorf("could not determine config path")
	}
	credentialsConfigPath := filepath.Join(ConfigDir, "credentials.toml")
	if credentialsConfigPath == "" {
		return fmt.Errorf("could not determine server config path")
	}

	// Create config files if missing
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		if err := createDefaultConfig(configPath, defaultConfig, "app", 0644); err != nil {
			return fmt.Errorf("failed to create default config: %w", err)
		}
	}
	if _, err := os.Stat(credentialsConfigPath); os.IsNotExist(err) {
		if err := createDefaultConfig(credentialsConfigPath, defaultServerConfig, "server", 0600); err != nil {
			return fmt.Errorf("failed to create default credential config: %w", err)
		}
	}

	// Read config files
	configFile, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("could not open config file: %v", err)
	}
	serverConfigFile, err := os.ReadFile(credentialsConfigPath)
	if err != nil {
		return fmt.Errorf("could not open config file: %v", err)
	}

	// Load default config values
	if err := toml.Unmarshal(defaultConfig, &AppConfig); err != nil {
		return fmt.Errorf("could not decode default config: %v", err)
	}
	if err := toml.Unmarshal(defaultServerConfig, &AppServerConfig); err != nil {
		return fmt.Errorf("could not decode default server config: %v", err)
	}

	// Load configs into variables
	var userConfig Config
	var userServerConfig ServerConfig
	if err := toml.Unmarshal(configFile, &userConfig); err != nil {
		return fmt.Errorf("could not decode user config: %v", err)
	}
	if err := toml.Unmarshal(serverConfigFile, &userServerConfig); err != nil {
		return fmt.Errorf("could not decode user server config: %v", err)
	}

	// Overwrite config values with user custom values
	if err := toml.Unmarshal(configFile, &AppConfig); err != nil {
		return fmt.Errorf("could not decode user config: %v", err)
	}
	if err := toml.Unmarshal(serverConfigFile, &AppServerConfig); err != nil {
		return fmt.Errorf("could not decode user server config: %v", err)
	}

	configChanged := !reflect.DeepEqual(userConfig, AppConfig)
	serverConfigChanged := !reflect.DeepEqual(userServerConfig, AppServerConfig)

	// Save if keys were actually added/changed
	if configChanged {
		if err := SaveConfig(configPath, AppConfig, 0644); err != nil {
			log.Printf("Warning: failed to migrate config file with new defaults: %v", err)
		}
	}

	if serverConfigChanged {
		if err := SaveConfig(credentialsConfigPath, AppServerConfig, 0600); err != nil {
			log.Printf("Warning: failed to migrate credential file with new defaults: %v", err)
		}
	}

	return nil
}

func SaveConfig(path string, data any, perms os.FileMode) error {
	if path == "" {
		return fmt.Errorf("could not determine path")
	}

	// Create config dir
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}

	// Process config
	tomlData, err := toml.Marshal(data)
	if err != nil {
		return err
	}

	// Write config
	return os.WriteFile(path, tomlData, perms)
}
