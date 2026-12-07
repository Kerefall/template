package main

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestParseOptions_Defaults(t *testing.T) {
	t.Setenv("BROKER_BROKERS", "a:1, b:2")
	t.Setenv("TRIP_COMMANDS_TOPIC", "commands")

	opts, err := parseOptions(nil)
	require.NoError(t, err)
	require.Equal(t, []string{"a:1", "b:2"}, opts.brokers)
	require.Equal(t, "commands", opts.topic)
	require.Equal(t, 1, opts.repeat)
	require.NotEqual(t, uuid.Nil, opts.commandID)
	require.NotEqual(t, uuid.Nil, opts.driverID)
}

func TestParseOptions_Errors(t *testing.T) {
	for _, args := range [][]string{
		{"-repeat", "0"},
		{"-command-id", "nope"},
		{"-brokers", " , "},
	} {
		_, err := parseOptions(args)
		require.Error(t, err, args)
	}
}

func TestCommandBody(t *testing.T) {
	opts, err := parseOptions([]string{"-brokers", "x:1"})
	require.NoError(t, err)

	var valid map[string]any
	body, err := commandBody(opts)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &valid))
	for _, key := range []string{"command_id", "user_id", "driver_id", "start_point", "end_point", "price", "issued_at"} {
		require.Contains(t, valid, key)
	}
	require.Equal(t, opts.commandID.String(), valid["command_id"])

	opts.invalid = true
	var invalid map[string]any
	body, err = commandBody(opts)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &invalid))
	require.NotContains(t, invalid, "driver_id")
}
