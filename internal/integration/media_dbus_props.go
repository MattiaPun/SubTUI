//go:build linux || freebsd

package integration

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

func newProp(value interface{}, cb func(*prop.Change) *dbus.Error) *prop.Prop {
	return &prop.Prop{
		Value:    value,
		Writable: true,
		Emit:     prop.EmitTrue,
		Callback: cb,
	}
}

func newPlayerProps(p *tea.Program) map[string]*prop.Prop {
	return map[string]*prop.Prop{
		"PlaybackStatus": newProp("Paused", nil),
		"Rate":           newProp(1.0, nil),
		"Metadata":       newProp(map[string]interface{}{}, nil),
		"Volume": newProp(float64(1.0), func(c *prop.Change) *dbus.Error {
			vol, ok := c.Value.(float64)
			if !ok {
				return prop.ErrInvalidArg
			}
			if vol < 0 {
				vol = 0
			} else if vol > 1 {
				vol = 1
			}
			if p != nil {
				p.Send(SetVolumeMsg{Volume: vol})
			}
			return nil
		}),
		"Position":      newProp(int64(0), nil),
		"MinimumRate":   newProp(1.0, nil),
		"MaximumRate":   newProp(1.0, nil),
		"CanGoNext":     newProp(true, nil),
		"CanGoPrevious": newProp(true, nil),
		"CanPlay":       newProp(true, nil),
		"CanPause":      newProp(true, nil),
		"CanSeek":       newProp(true, nil),
		"CanControl":    newProp(true, nil),
	}
}

var rootProps = map[string]*prop.Prop{
	"CanQuit":             newProp(true, nil),
	"CanRaise":            newProp(false, nil),
	"HasTrackList":        newProp(false, nil),
	"Identity":            newProp("SubTUI", nil),
	"SupportedUriSchemes": newProp([]string{}, nil),
	"SupportedMimeTypes":  newProp([]string{}, nil),
}

func (m Metadata) ToMap() map[string]interface{} {
	return map[string]interface{}{
		"mpris:trackid":     dbus.ObjectPath("/org/mpris/MediaPlayer2/TrackList/NoTrack"),
		"mpris:length":      m.LengthInMicroseconds(),
		"xesam:title":       m.Title,
		"xesam:artist":      []string{m.Artist},
		"xesam:album":       m.Album,
		"xesam:albumArtist": []string{m.Artist},
		"mpris:artUrl":      m.ImageURL,
		"xesam:userRating":  m.Rating / 5.0,
	}
}
