package daemon

import (
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"voice/internal/bt"
)

const maxBTName = 64 // characters

var btAddrRE = regexp.MustCompile(`^(?i:[0-9a-f]{2}(:[0-9a-f]{2}){5})$`)

// BluetoothChanged has the panel told at once of a change. Pass it to the
// Bluetooth manager's change hook; it only pokes the hub.
func (d *Daemon) BluetoothChanged() { d.hub.poke() }

// bluetoothView is the panel's picture; nil without Bluetooth.
func (d *Daemon) bluetoothView() *bt.State {
	b := d.opt.Bluetooth
	if b == nil {
		return nil
	}
	s := b.State()
	if s.Devices == nil {
		s.Devices = []bt.Device{} // [] not null for the UI
	}
	return &s
}

func validBTName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", badRequest("имя не может быть пустым")
	case utf8.RuneCountInString(name) > maxBTName:
		return "", badRequest("имя длиннее 64 символов")
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		return "", badRequest("в имени недопустимые символы")
	}
	return name, nil
}

func (d *Daemon) btRoutes(api func(string, func(http.ResponseWriter, *http.Request) error)) {
	c := d.opt.Bluetooth
	// Without Bluetooth the routes still answer, with a clear 404.
	unavailable := func(w http.ResponseWriter, r *http.Request) error { return notFound("Bluetooth недоступен") }
	if c == nil {
		for _, p := range []string{"GET /bluetooth", "PATCH /bluetooth", "POST /bluetooth/visible", "DELETE /bluetooth/devices/{addr}"} {
			api(p, unavailable)
		}
		return
	}
	api("GET /bluetooth", func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, d.bluetoothView())
		return nil
	})
	api("PATCH /bluetooth", func(w http.ResponseWriter, r *http.Request) error {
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
		if b.Name != nil { // checked first: a bad name changes nothing
			var err error
			if name, err = validBTName(*b.Name); err != nil {
				return err
			}
		}
		if b.On != nil {
			var err error
			if *b.On {
				err = c.TurnOn(false)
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
		writeJSON(w, d.bluetoothView())
		return nil
	})
	api("POST /bluetooth/visible", func(w http.ResponseWriter, r *http.Request) error {
		if err := c.MakeVisible(); err != nil {
			return internal(err)
		}
		writeJSON(w, d.bluetoothView())
		return nil
	})
	api("DELETE /bluetooth/devices/{addr}", func(w http.ResponseWriter, r *http.Request) error {
		addr := r.PathValue("addr")
		if !btAddrRE.MatchString(addr) {
			return badRequest("неверный адрес устройства")
		}
		if err := c.Forget(strings.ToUpper(addr)); err != nil {
			return internal(err)
		}
		writeJSON(w, d.bluetoothView())
		return nil
	})
}

var _ BluetoothControl = (*bt.Manager)(nil)
