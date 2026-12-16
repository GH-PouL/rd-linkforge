package link

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

// Fake store with database-assigned IDs.
type hw7Store struct {
	mu     sync.Mutex
	nextID uint64
	byCode map[string]Link
	inputs []Link
}

func newHW7Store() *hw7Store {
	return &hw7Store{
		nextID: 1,
		byCode: make(map[string]Link),
	}
}

func (s *hw7Store) Create(ctx context.Context, l Link) (Link, error) {
	if err := ctx.Err(); err != nil {
		return Link{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.inputs = append(s.inputs, l)

	if _, exists := s.byCode[l.Code]; exists {
		return Link{}, ErrAliasTaken
	}

	l.ID = s.nextID
	s.nextID++
	s.byCode[l.Code] = l

	return l, nil
}

func (s *hw7Store) ByCode(ctx context.Context, code string) (Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	l, ok := s.byCode[code]
	if !ok {
		return Link{}, ErrNotFound
	}

	return l, nil
}

func (s *hw7Store) ListByOwner(context.Context, string, Page) ([]Link, error) {
	return nil, nil
}

func (s *hw7Store) Delete(context.Context, uint64) error {
	return nil
}

var _ Store = (*hw7Store)(nil)

// Fake generator with predictable codes.
type hw7Generator struct {
	mu    sync.Mutex
	codes []string
	calls int
	err   error
}

func (g *hw7Generator) Next() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	i := g.calls
	g.calls++

	if g.err != nil {
		return "", g.err
	}

	if i < len(g.codes) {
		return g.codes[i], nil
	}

	return fmt.Sprintf("gen%06d", i), nil
}

var _ CodeGenerator = (*hw7Generator)(nil)

func hw7Request(alias string) ShortenRequest {
	return ShortenRequest{
		Target:  "https://example.com",
		OwnerID: "u1",
		Alias:   alias,
	}
}

func TestHW7GeneratedCodeAndDatabaseID(t *testing.T) {
	st := newHW7Store()
	g := &hw7Generator{codes: []string{"abc123"}}

	svc := NewService(st, WithCodeGenerator(g))

	got, err := svc.Shorten(context.Background(), hw7Request(""))
	if err != nil {
		t.Fatal(err)
	}

	if got.ID != 1 || got.Code != "abc123" {
		t.Errorf("unexpected link: %+v", got)
	}

	if len(st.inputs) != 1 || st.inputs[0].ID != 0 {
		t.Errorf("store must receive ID 0: %+v", st.inputs)
	}

	if g.calls != 1 {
		t.Errorf("generator calls = %d, want 1", g.calls)
	}
}

func TestHW7GeneratedCodeCollisionRetry(t *testing.T) {
	st := newHW7Store()
	g := &hw7Generator{
		codes: []string{"taken", "taken", "fresh"},
	}

	svc := NewService(st, WithCodeGenerator(g))
	ctx := context.Background()

	if _, err := svc.Shorten(ctx, hw7Request("taken")); err != nil {
		t.Fatal(err)
	}

	got, err := svc.Shorten(ctx, hw7Request(""))
	if err != nil {
		t.Fatal(err)
	}

	if got.Code != "fresh" || g.calls != 3 {
		t.Errorf("link = %+v, calls = %d", got, g.calls)
	}
}

func TestHW7GeneratedCodeThreeCollisions(t *testing.T) {
	st := newHW7Store()
	g := &hw7Generator{
		codes: []string{"taken", "taken", "taken", "fresh"},
	}

	svc := NewService(st, WithCodeGenerator(g))
	ctx := context.Background()

	if _, err := svc.Shorten(ctx, hw7Request("taken")); err != nil {
		t.Fatal(err)
	}

	_, err := svc.Shorten(ctx, hw7Request(""))

	if !errors.Is(err, ErrAliasTaken) {
		t.Errorf("err = %v, want ErrAliasTaken", err)
	}

	if g.calls != 3 {
		t.Errorf("generator calls = %d, want 3", g.calls)
	}
}

func TestHW7AliasDoesNotUseGenerator(t *testing.T) {
	st := newHW7Store()
	g := &hw7Generator{}
	svc := NewService(st, WithCodeGenerator(g))
	ctx := context.Background()

	got, err := svc.Shorten(ctx, hw7Request("my-alias"))
	if err != nil {
		t.Fatal(err)
	}

	if got.Code != "my-alias" {
		t.Errorf("code = %q, want my-alias", got.Code)
	}

	_, err = svc.Shorten(ctx, hw7Request("my-alias"))

	var ae *AliasError

	if !errors.Is(err, ErrAliasTaken) ||
		!errors.As(err, &ae) ||
		ae.Alias != "my-alias" {
		t.Errorf("unexpected alias error: %v", err)
	}

	if g.calls != 0 {
		t.Errorf("generator calls = %d, want 0", g.calls)
	}

	if len(st.inputs) != 2 {
		t.Errorf("store calls = %d, want 2", len(st.inputs))
	}
}

func TestHW7GeneratorError(t *testing.T) {
	boom := errors.New("generator failed")

	st := newHW7Store()
	g := &hw7Generator{err: boom}

	svc := NewService(st, WithCodeGenerator(g))

	_, err := svc.Shorten(context.Background(), hw7Request(""))

	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want wrapped generator error", err)
	}

	if len(st.inputs) != 0 {
		t.Error("store was called after generator failure")
	}
}

func TestHW7ConcurrentShorten(t *testing.T) {
	const workers = 20
	const perWorker = 50
	const total = workers * perWorker

	st := newHW7Store()
	g := &hw7Generator{}

	svc := NewService(st, WithCodeGenerator(g))

	var wg sync.WaitGroup

	results := make(chan Link, total)

	for i := 0; i < workers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for j := 0; j < perWorker; j++ {
				l, err := svc.Shorten(
					context.Background(),
					hw7Request(""),
				)
				if err != nil {
					t.Error(err)
					return
				}

				results <- l
			}
		}()
	}

	wg.Wait()
	close(results)

	ids := make(map[uint64]bool, total)
	codes := make(map[string]bool, total)

	for l := range results {
		if l.ID == 0 || ids[l.ID] {
			t.Errorf("invalid or duplicate ID: %d", l.ID)
		}

		if codes[l.Code] {
			t.Errorf("duplicate code: %q", l.Code)
		}

		ids[l.ID] = true
		codes[l.Code] = true
	}

	if len(ids) != total || len(codes) != total {
		t.Errorf("IDs = %d, codes = %d, want %d",
			len(ids), len(codes), total)
	}

	for _, l := range st.inputs {
		if l.ID != 0 {
			t.Errorf("store received ID %d, want 0", l.ID)
		}
	}
}
