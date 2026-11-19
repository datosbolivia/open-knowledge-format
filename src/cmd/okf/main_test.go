package main

import (
	"flag"
	"reflect"
	"testing"
)

func TestParseFlexibleFlags_DynamicBoolAndDoubleDash(t *testing.T) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	mcp := fs.Bool("mcp", false, "")
	port := fs.String("port", "8000", "")

	parseFlexibleFlags(fs, []string{"bundle_dir", "-mcp", "-port", "9090"})
	if !*mcp {
		t.Errorf("expected -mcp=true via fs.Lookup IsBoolFlag")
	}
	if *port != "9090" {
		t.Errorf("expected -port=9090, got %q", *port)
	}
	if !reflect.DeepEqual(fs.Args(), []string{"bundle_dir"}) {
		t.Errorf("expected positional [bundle_dir], got %v", fs.Args())
	}
}

func TestParseFlexibleFlags_StopAfterFirstPositionalForRun(t *testing.T) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	bundle := fs.String("bundle", "", "")
	noSync := fs.Bool("no-sync", false, "")

	// Child script flags (--url, --help) after script_path must pass verbatim to fs.Args()[1:]
	args := []string{"-bundle", "/tmp/b", "-no-sync", "connectors/ckan/read_ckan.py", "--url", "https://datos.gob.bo", "--help"}
	parseFlexibleFlags(fs, args, true)

	if *bundle != "/tmp/b" || !*noSync {
		t.Fatalf("expected okf flags parsed before script_path, got bundle=%q noSync=%v", *bundle, *noSync)
	}
	wantPositional := []string{"connectors/ckan/read_ckan.py", "--url", "https://datos.gob.bo", "--help"}
	if !reflect.DeepEqual(fs.Args(), wantPositional) {
		t.Fatalf("expected child args preserved verbatim %v, got %v", wantPositional, fs.Args())
	}
}
