//go:build !nomic

package main

import "testing"

// Урезанный по форме вывод pw-dump: массив объектов разных типов.
const dumpFixture = `[
  {"id": 0, "type": "PipeWire:Interface:Core", "info": {"props": {"core.name": "pipewire-0"}}},
  {"id": 31, "type": "PipeWire:Interface:Client", "info": {"props": {"application.name": "WirePlumber"}}},
  {"id": 40, "type": "PipeWire:Interface:Metadata", "metadata": [{"subject": 0, "key": "default.audio.source"}]},
  {"id": 50, "type": "PipeWire:Interface:Node", "info": {"state": "running",
     "props": {"media.class": "Audio/Source", "node.name": "alsa_input.usb-mic", "object.serial": 50}}},
  {"id": 60, "type": "PipeWire:Interface:Node", "info": {"state": "running",
     "props": {"media.class": "Stream/Output/Audio", "application.name": "Firefox", "object.serial": 60}}},
  {"id": 80, "type": "PipeWire:Interface:Node", "info": {"state": "running",
     "props": {"media.class": "Stream/Input/Audio", "application.name": "Discord", "object.serial": 123}}},
  {"id": 81, "type": "PipeWire:Interface:Node", "info": {"state": "idle",
     "props": {"media.class": "Stream/Input/Audio", "node.name": "OBS", "object.serial": "456"}}},
  {"id": 90, "type": "PipeWire:Interface:Port", "info": null}
]`

func TestParseCaptureStreams(t *testing.T) {
	got, err := parseCaptureStreams([]byte(dumpFixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("ожидалось 2 потока записи, получено %d: %+v", len(got), got)
	}
	if got[0] != (captureStream{80, 123, "Discord"}) {
		t.Errorf("поток 1: %+v", got[0])
	}
	if got[1] != (captureStream{81, 456, "OBS"}) { // serial строкой, имя из node.name
		t.Errorf("поток 2: %+v", got[1])
	}
	for _, s := range got {
		if s.ID == 50 {
			t.Error("устройство-источник (Audio/Source) глушить нельзя: это и есть аппаратный путь")
		}
	}
	if _, err := parseCaptureStreams([]byte("не json")); err == nil {
		t.Error("ожидалась ошибка на некорректный JSON")
	}
	if got, _ := parseCaptureStreams([]byte("[]")); len(got) != 0 {
		t.Error("пустой дамп должен давать пустой список")
	}
}
