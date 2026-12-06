package mcp

import (
	"context"
	"time"
)

// DispatchObservation is the metadata-only record of one tools/call return.
type DispatchObservation struct {
	ServerName string
	ToolName   string
	ClientName string
	ReplicaID  int
	HasReplica bool
	// DownstreamAttempted is true only after client.CallTool returns.
	// HasReplica is earlier: a schema-pin block or an MRTR mismatch can
	// select a replica and still never call it.
	DownstreamAttempted bool
	Transport           string
	NetworkTransport    string
	ServerAddress       string
	ServerPort          int
	HasServerPort       bool
	MethodName          string
	OperationName       string
	ProtocolVersion     string
	TotalDuration       time.Duration
	DownstreamDuration  time.Duration
	Disposition         string
	Stage               string
	Reason              string
	ErrorType           string
	Usage               ToolCallSummary
	HasUsage            bool
}

// DispatchObserver is notified once at the end of every tools/call return
// path. The metrics package implements it. The gateway does not import the
// metric SDK.
type DispatchObserver interface {
	ObserveDispatch(ctx context.Context, obs DispatchObservation)
}
