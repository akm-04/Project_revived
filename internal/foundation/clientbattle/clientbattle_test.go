package clientbattle

import (
	"context"
	"reflect"
	"testing"
)

func TestWithRequestCarriesEveryHeaderValueInWireOrder(t *testing.T) {
	values := []string{"GXB_CLIENT_ENGINE_V1;first", "GXB_CLIENT_ENGINE_V1;second"}
	ctx := WithRequest(context.Background(), Request{HeaderValues: values, DeviceID: "device-a"})

	carried, ok := FromContext(ctx)
	if !ok {
		t.Fatal("FromContext did not find the attached request")
	}
	if !reflect.DeepEqual(carried.HeaderValues, values) {
		t.Fatalf("header values = %#v, want %#v", carried.HeaderValues, values)
	}
	if carried.DeviceID != "device-a" {
		t.Fatalf("device id = %q, want device-a", carried.DeviceID)
	}
}

func TestWithRequestCopiesTheValues(t *testing.T) {
	values := []string{"first"}
	ctx := WithRequest(context.Background(), Request{HeaderValues: values})
	values[0] = "mutated"

	carried, _ := FromContext(ctx)
	if carried.HeaderValues[0] != "first" {
		t.Fatalf("carried value = %q after the caller mutated its slice", carried.HeaderValues[0])
	}
	carried.HeaderValues[0] = "mutated-again"
	again, _ := FromContext(ctx)
	if again.HeaderValues[0] != "first" {
		t.Fatalf("second read = %q after the first read mutated its copy", again.HeaderValues[0])
	}
}

func TestFromContextWithoutRequest(t *testing.T) {
	carried, ok := FromContext(context.Background())
	if ok || carried.HeaderValues != nil || carried.DeviceID != "" {
		t.Fatalf("FromContext(background) = %#v, %v, want zero and false", carried, ok)
	}
}

func TestWithRequestSurvivesWithoutCancel(t *testing.T) {
	values := []string{"value"}
	ctx := WithRequest(context.Background(), Request{HeaderValues: values})
	detached, cancel := context.WithCancel(ctx)
	cancel()

	carried, ok := FromContext(context.WithoutCancel(detached))
	if !ok || len(carried.HeaderValues) != 1 || carried.HeaderValues[0] != "value" {
		t.Fatalf("detached context lost the carriage: %#v, %v", carried, ok)
	}
}
