package version

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDeploymentImagesMatchApplicationVersion(t *testing.T) {
	t.Helper()
	root := filepath.Join("..", "..")
	files := []string{
		"docker-compose.yml",
		"docker-compose.build.yml",
	}
	imageVersion := regexp.MustCompile(`gemsnote:(?:\$\{GEMSNOTE_VERSION:-)?([0-9]+\.[0-9]+\.[0-9]+)`) // optional Compose default wrapper
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		matches := imageVersion.FindAllStringSubmatch(string(data), -1)
		if len(matches) == 0 {
			t.Fatalf("%s has no versioned Gemsnote image", name)
		}
		for _, match := range matches {
			if match[1] != Current {
				t.Errorf("%s image version = %q, application version = %q", name, match[1], Current)
			}
		}
	}
}

func TestReleaseImageReceivesCanonicalVersion(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(data)
	for _, required := range []string{
		"app/version/VERSION",
		"GEMSNOTE_VERSION=${{ needs.validate.outputs.version }}",
		"org.opencontainers.image.version=${{ needs.validate.outputs.version }}",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("release workflow does not derive image metadata from the canonical version: missing %q", required)
		}
	}
}

func TestHistoricalMongoAndLocalBuildAreSeparate(t *testing.T) {
	root := filepath.Join("..", "..")
	mongo, err := os.ReadFile(filepath.Join(root, "docker-compose.mongodb-1.0.0.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"https://github.com/gemsnote/gemsnote.git#1.0.0", "image: gemsnote:1.0.0"} {
		if !strings.Contains(string(mongo), required) {
			t.Fatalf("MongoDB deployment must pin historical source and image: %s", required)
		}
	}
	if strings.Contains(string(mongo), "GEMSNOTE_AI_") || strings.Contains(string(mongo), "gemsnote-worker:") {
		t.Fatal("historical MongoDB deployment must not include AI or current workers")
	}
	build, err := os.ReadFile(filepath.Join(root, "docker-compose.build.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(build), "image: gemsnote:${GEMSNOTE_VERSION:-") != 2 {
		t.Fatal("server and combined worker must use the same versioned local image")
	}
	if strings.Contains(string(build), "profiles:") {
		t.Fatal("build services must start without profiles")
	}
	for _, required := range []string{`"-mode", "all"`, `source: ${GEMSNOTE_CONFIG:-./conf/app.conf-docker}`} {
		if !strings.Contains(string(build), required) {
			t.Fatalf("missing optional build service configuration: %s", required)
		}
	}
}
