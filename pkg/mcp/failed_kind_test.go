package mcp

import (
	"errors"
	"testing"
)

func TestStatus_FailedExternalCarriesKind(t *testing.T) {
	g := NewGateway()
	g.registrationKinds = map[string]registrationKind{
		"ext": {ExpectedRegistration: ExpectedRegistration{External: true, Transport: "http"}},
	}
	g.RecordRegistrationFailure("ext", errors.New("image pull failed"))
	var row MCPServerStatus
	var found bool
	for _, st := range g.Status() {
		if st.Name == "ext" {
			row = st
			found = true
		}
	}
	if !found {
		t.Fatal("failed server omitted from status")
	}
	if !row.External || row.Transport != "http" || !row.RegistrationFailed {
		t.Fatalf("row = %+v", row)
	}
}
