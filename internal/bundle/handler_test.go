package bundle

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func TestHandlerExpression(t *testing.T) {
	for _, tc := range []struct{ runtime, expression, source, override string }{
		{"nodejs24.x", "  api #1/messages.ts  ", "api #1/messages.ts", ""},
		{"nodejs22.x", "api/messages.mts>>index.create", "api/messages.mts", "index.create"},
		{"java21", "src/Messages.java >> example.Messages::list", "src/Messages.java", "example.Messages::list"},
		{"dotnet10", `C:\My App\Orders.csproj >> Orders::Api.Messages::List`, `C:\My App\Orders.csproj`, "Orders::Api.Messages::List"},
		{"ruby3.4", "messages.rb >> messages.Api.process ", "messages.rb", "messages.Api.process"},
		{"python3.13", "messages.py>> messages.create", "messages.py", "messages.create"},
	} {
		h, err := parseHandler(tc.runtime, tc.expression)
		if err != nil || h.source != tc.source || h.override != tc.override {
			t.Errorf("%q: got %q, %q, %v", tc.expression, h.source, h.override, err)
		}
	}
}

func TestHandlerErrorsBeforeBuild(t *testing.T) {
	for _, tc := range []struct{ runtime, expression, want string }{
		{"nodejs24.x", " ", "file path"},
		{"nodejs24.x", " >> index.create", "file path"},
		{"nodejs24.x", "invalid\x00.ts", "file path"},
		{"nodejs24.x", "messages.ts >> ", "after >>"},
		{"nodejs24.x", "messages.ts >>> index.create", "single >>"},
		{"nodejs24.x", "messages.ts >> index.create >> index.other", "single >>"},
		{"nodejs24.x", "messages.ts >> index. create", "whitespace"},
		{"nodejs24.x", "messages.ts >> " + strings.Repeat("x", 129), "128"},
		{"nodejs24.x", "messages.py >> index.ts", "unsupported target_runtime"},
		{"provided.al2023", "main.go >> handler", "do not support >>"},
		{"provided.al2023", "main.rs >> handler", "do not support >>"},
		{"dotnet10", "Messages.cs >> Orders::Api.Messages::List", "do not support >>"},
	} {
		err := ValidateHandler(tc.runtime, tc.expression)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: want %q, got %v", tc.expression, tc.want, err)
		}
	}
}

func TestHandlerSelectionDoesNotChangeArtifact(t *testing.T) {
	for _, tc := range []struct{ runtime, source, code, handler, override string }{
		{"nodejs24.x", "api/messages.ts", "export const handler = () => 1, create = () => 2", "index.handler", "index.create"},
		{"python3.13", "api/messages.py", "def handler(e, c): return 1\ndef create(e, c): return 2", "messages.handler", "messages.create"},
		{"ruby3.4", "api/messages.rb", "def handler(**); 1; end\ndef create(**); 2; end", "messages.handler", "messages.create"},
	} {
		t.Run(tc.runtime, func(t *testing.T) {
			root := t.TempDir()
			writeSource(t, root, filepath.FromSlash(tc.source), tc.code)
			req := Request{Session: &Session{}, WorkingDirectory: root, TargetRuntime: tc.runtime, Entrypoint: tc.source, Name: "messages"}
			t.Cleanup(req.Session.Close)
			first, err := Build(t.Context(), req)
			if err != nil || first.ResolvedHandler != tc.handler {
				t.Fatalf("default handler %q, want %q: %v", first.ResolvedHandler, tc.handler, err)
			}
			req.Entrypoint += " >> " + tc.override
			second, err := Build(t.Context(), req)
			first.ResolvedHandler = tc.override
			if err != nil || first != second {
				t.Fatalf("expected only the handler to change: want %+v, got %+v, %v", first, second, err)
			}
		})
	}
}

func TestConcurrentHandlerBuilds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		release := make(chan struct{})
		b := builder{build: func(context.Context, Request) ([]File, error) {
			calls.Add(1)
			<-release
			return []File{{Path: "messages.py"}}, nil
		}}
		req := Request{Session: &Session{}, TargetRuntime: "python3.13", Entrypoint: "messages.py"}
		results := make(chan []File, 3)
		build := func(r Request) {
			files, err := b.buildFiles(t.Context(), r)
			if err != nil {
				t.Error(err)
			}
			results <- files
		}
		for _, name := range []string{"create", "delete"} {
			req.Name = name
			go build(req)
		}
		synctest.Wait()
		close(release)
		first, second := <-results, <-results
		if calls.Load() != 1 || &first[0] == &second[0] {
			t.Fatal("expected one build with independent slices for the two ZIP writers")
		}
		build(req)
		if calls.Load() != 2 {
			t.Fatal("a later read must rebuild from current sources")
		}
	})
}
