package settings

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"prism/internal/library"
)

func TestPartialSettingsValidation(t *testing.T) {
	base := Defaults()
	v, err := Apply(base, []byte(`{"theme":"dark","indexing":{"auto":{"backlog":{"count":0},"age":{"hours":9999}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if *v.Theme != "dark" || !v.Indexing.Auto.On || !v.Indexing.Auto.Backlog.Remind || v.Indexing.Auto.Backlog.Count != 1 || v.Indexing.Auto.Age.Hours != 8760 || !v.GPU {
		t.Fatalf("invalid merge: %+v", v)
	}
	for _, raw := range []string{
		`{"gpu":null}`, `{"language":"fr"}`, `{"models":{}}`, `{"unknown":1}`,
		`{"gpu":true,"gpu":false}`, `{"indexing":{"auto":{"oops":true}}}`,
		`{"downloadName":[{"type":"text","text":"../a"}]}`,
		`{"downloadName":[{"type":"key","kind":"agg","id":"file.ext"}]}`,
		`{"downloadName":[{"type":"text","text":"CON.txt"}]}`,
		`{"indexing":{"upload":{"kinds":["bad"]}}}`,
	} {
		if _, err := Apply(v, []byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %s: %v", raw, err)
		}
	}
	w, err := Apply(v, []byte(`{"theme":null,"indexing":{"upload":{"kinds":["metadata"]}}}`))
	if err != nil || w.Theme != nil || *v.Theme != "dark" || !reflect.DeepEqual(v.Indexing.Upload.Kinds, kinds) {
		t.Fatalf("patch mutated input or failed to clear theme: %v", err)
	}
}

func TestCancelledInitializationCanInheritOnRetry(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := library.Open(ctx, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	inherit := Defaults()
	inherit.Language = "zh-CN"
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = Initialize(stopped, s, &inherit); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled initialize: %v", err)
	}
	if err = s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(ctx, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	v, err := Initialize(ctx, s, &inherit)
	if err != nil || !reflect.DeepEqual(v, inherit) {
		t.Fatalf("retry lost inherited settings: %+v %v", v, err)
	}
}

func TestInheritancePersistenceAndAtomicPatch(t *testing.T) {
	ctx := t.Context()
	first, second := t.TempDir(), t.TempDir()
	open := func(dir string, inherit *Values) (*library.Session, Values) {
		t.Helper()
		s, err := library.Open(ctx, dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := s.Close(context.Background()); err != nil {
				t.Error(err)
			}
		})
		v, err := Initialize(ctx, s, inherit)
		if err != nil {
			t.Fatal(err)
		}
		return s, v
	}
	a, _ := open(first, nil)
	want, err := Patch(ctx, a, []byte(`{"language":"zh-CN","theme":"dark","gpu":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Close(ctx); err != nil {
		t.Fatal(err)
	}
	b, got := open(second, &want)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("new library did not inherit settings")
	}
	other, err := Patch(ctx, b, []byte(`{"language":"en","indexing":{"auto":{"backlog":{"count":33}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Patch(ctx, b, []byte(`{"language":"zh-CN","whiteboard":"bad"}`)); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	got, err = Get(ctx, b)
	if err != nil || !reflect.DeepEqual(got, other) {
		t.Fatalf("failed patch changed stored settings: %+v %v", got, err)
	}
	_, original := open(first, &other)
	if !reflect.DeepEqual(original, want) {
		t.Fatalf("existing settings overwritten: %+v", original)
	}
}
