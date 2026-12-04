package main

import (
	"reflect"
	"testing"
)

func TestParseArgs(t *testing.T) {
	for _, test := range []struct {
		name    string
		args    []string
		want    cliOptions
		wantErr bool
	}{
		{name: "home"},
		{name: "help", args: []string{"-h"}, want: cliOptions{action: "help"}},
		{name: "version", args: []string{"--version"}, want: cliOptions{action: "version"}},
		{name: "bottle", args: []string{"-b"}, want: cliOptions{action: "bottle"}},
		{
			name: "playback inputs and options",
			args: []string{"--no-update", "song.flac", "-r", "https://example.org/song", "search query"},
			want: cliOptions{
				restoreSession: true, skipUpdate: true,
				playbackInputs: []string{"song.flac", "https://example.org/song", "search query"},
			},
		},
		{
			name: "literal playback inputs",
			args: []string{"--", "--update", "-song.flac"},
			want: cliOptions{playbackInputs: []string{"--update", "-song.flac"}},
		},
		{name: "unsupported update option", args: []string{"--update"}, wantErr: true},
		{name: "unknown short option", args: []string{"-x"}, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseArgs(test.args)
			if (err != nil) != test.wantErr {
				t.Fatalf("parseArgs(%q) error = %v, want error %v", test.args, err, test.wantErr)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("parseArgs(%q) = %+v, want %+v", test.args, got, test.want)
			}
		})
	}
}
