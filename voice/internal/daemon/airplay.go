package daemon

import (
	"net/http"

	"voice/internal/airplay"
)

// AirPlayChanged wakes SSE subscribers when AirPlay state changes.
func (d *Daemon) AirPlayChanged() { d.hub.poke() }

func (d *Daemon) airplayView() *airplay.State {
	a := d.opt.AirPlay
	if a == nil {
		return nil
	}
	s := a.State()
	return &s
}

func (d *Daemon) airplayRoutes(api func(string, func(http.ResponseWriter, *http.Request) error)) {
	c := d.opt.AirPlay
	unavailable := func(w http.ResponseWriter, r *http.Request) error { return notFound("AirPlay недоступен") }
	if c == nil {
		for _, p := range []string{"GET /airplay", "PATCH /airplay", "POST /airplay/disconnect"} {
			api(p, unavailable)
		}
		return
	}
	api("GET /airplay", func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, d.airplayView())
		return nil
	})
	api("PATCH /airplay", func(w http.ResponseWriter, r *http.Request) error {
		var b struct {
			On   *bool   `json:"on"`
			Name *string `json:"name"`
		}
		if err := decode(r, &b); err != nil {
			return badRequest("неверный запрос: " + err.Error())
		}
		if b.On == nil && b.Name == nil {
			return badRequest("нужно поле on или name")
		}
		name := ""
		if b.Name != nil {
			var err error
			if name, err = validBTName(*b.Name); err != nil {
				return err
			}
		}
		if b.On != nil {
			var err error
			if *b.On {
				err = c.TurnOn()
			} else {
				err = c.TurnOff()
			}
			if err != nil {
				return internal(err)
			}
		}
		if b.Name != nil {
			if err := c.SetName(name); err != nil {
				return internal(err)
			}
		}
		writeJSON(w, d.airplayView())
		return nil
	})
	api("POST /airplay/disconnect", func(w http.ResponseWriter, r *http.Request) error {
		if err := c.Disconnect(); err != nil {
			return internal(err)
		}
		writeJSON(w, d.airplayView())
		return nil
	})
}

var _ AirPlayControl = (*airplay.Manager)(nil)
