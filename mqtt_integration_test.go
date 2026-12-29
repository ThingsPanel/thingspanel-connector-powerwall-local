package main

import (
	"context"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestActualLoopbackMQTT(t *testing.T) {
	broker := os.Getenv("TP819_MQTT_BROKER")
	if broker == "" {
		t.Skip("isolated test-only broker not provided")
	}
	u, e := url.Parse(broker)
	if e != nil || u.Scheme != "tcp" || u.Hostname() != "127.0.0.1" {
		t.Fatal("only dedicated loopback MQTT broker allowed")
	}
	s, _, _ := mockGateway(t, telemetryFixture, false)
	defer s.Close()
	h := newHandler(sdk.ConnectorInfo{MQTTBroker: broker}, certPEM(s))
	defer h.clearBindings()
	msgs := make(chan string, 10)
	sub := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(broker).SetClientID("tp819-p041-test-sub").SetAutoReconnect(false))
	tok := sub.Connect()
	if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatal("subscriber connection")
	}
	defer sub.Disconnect(100)
	tok = sub.Subscribe("devices/#", 1, func(_ mqtt.Client, m mqtt.Message) { msgs <- m.Topic() + " " + string(m.Payload()) })
	if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatal("subscriber failed")
	}
	v := fixtureVoucher(s)
	v["remote_id"] = "fixture-pw/grid"
	if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "p041-fixture", AccessToken: "test-fake-device", DeviceConfig: v}); e != nil {
		t.Fatal(e)
	}
	h.runJob(context.Background(), h.jobs()[0])
	got := map[string]bool{}
	deadline := time.After(5 * time.Second)
	for len(got) < 2 {
		select {
		case line := <-msgs:
			if strings.HasPrefix(line, "devices/telemetry ") && strings.Contains(line, `"power":-500`) && strings.Contains(line, `"observed_at"`) {
				got["data"] = true
			}
			if line == "devices/status/p041-fixture 1" {
				got["status"] = true
			}
		case <-deadline:
			t.Fatal("wire payload/status missing", got)
		}
	}
}
