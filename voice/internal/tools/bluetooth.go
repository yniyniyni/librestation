package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"voice/internal/agent"
	"voice/internal/bt"
)

// BluetoothState is bt.Manager as the tool uses it.
type BluetoothState interface {
	TurnOn(visible bool) error
	TurnOff() error
	State() bt.State
}

// Bluetooth turns the speaker's Bluetooth on and off and tells its state.
type Bluetooth struct{ B BluetoothState }

func (Bluetooth) Decl() agent.FuncDecl {
	return agent.FuncDecl{
		Name: "bluetooth",
		Description: "Bluetooth of this speaker, to play music from a phone. on turns it on and makes the speaker " +
			"visible for pairing: \"подключи телефон\", \"включи блютуз\"; tell the user the name the result gives. " +
			"off turns it off. status says whether it is on and what is connected.",
		Params: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"on", "off", "status"}},
			},
			"required": []string{"action"},
		},
	}
}

func (b Bluetooth) Run(_ context.Context, args map[string]any) (map[string]any, error) {
	if b.B == nil {
		return nil, errors.New("Bluetooth недоступен")
	}
	action, _ := args["action"].(string)
	switch action {
	case "on":
		if err := b.B.TurnOn(true); err != nil {
			return nil, err
		}
		name := b.B.State().Name
		return map[string]any{"ok": true, "name": name,
			"result": fmt.Sprintf("Bluetooth включён, колонка видна как «%s»", name)}, nil
	case "off":
		if err := b.B.TurnOff(); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "result": "Bluetooth выключен"}, nil
	case "status":
		return map[string]any{"result": statusWords(b.B.State())}, nil
	}
	return nil, fmt.Errorf("unknown action %q", action)
}

func statusWords(s bt.State) string {
	if !s.On {
		return "Bluetooth выключен"
	}
	var names []string
	for _, d := range s.Devices {
		if d.Connected {
			names = append(names, d.Name)
		}
	}
	switch {
	case len(names) > 0:
		return "Bluetooth включён, подключено: " + strings.Join(names, ", ")
	case s.Visible:
		return fmt.Sprintf("Bluetooth включён, колонка видна как «%s», ничего не подключено", s.Name)
	}
	return "Bluetooth включён, ничего не подключено"
}
