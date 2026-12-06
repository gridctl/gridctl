package config

import "gopkg.in/yaml.v3"

// a2aRemovedMessage is the refusal for a leftover a2a server.
const a2aRemovedMessage = "the experimental A2A adapter was removed in v1.0.0-rc.11; remove this server"

// RemovedA2A keeps a leftover a2a key decodable so validation can refuse it
// by name. It stores nothing: an old block, including a bearer token, is
// discarded at decode.
type RemovedA2A struct{}

// UnmarshalYAML accepts any node and retains none of it.
func (*RemovedA2A) UnmarshalYAML(*yaml.Node) error { return nil }
