package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestModelOptions(t *testing.T) {
	p := Profile{Model: "b", Models: []string{"a", "c"}}
	if got := modelOptions("x", p); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Fatalf("configured: %v", got)
	}
	p = Profile{Model: "only"}
	if got := modelOptions("nocache", p); !slices.Equal(got, []string{"only"}) {
		t.Fatalf("fallback: %v", got)
	}
}

func TestFetchModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"data":[{"id":"z-model"},{"id":"a-model"}]}`))
	}))
	defer srv.Close()
	ids, err := fetchModels(context.Background(), Profile{BaseURL: srv.URL + "/v1"}, "k")
	if err != nil || !slices.Equal(ids, []string{"a-model", "z-model"}) {
		t.Fatalf("%v %v", ids, err)
	}
}
