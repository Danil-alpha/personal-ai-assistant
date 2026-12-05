package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// newTestStore подключается к БД из TEST_DATABASE_URL и создаёт id тестового пользователя,
// воспоминания и сессии которого удаляются после теста. Без переменной тест пропускается.
func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	t.Cleanup(st.Close)

	userID := fmt.Sprintf("test-store-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), databaseURL)
		if err != nil {
			t.Errorf("cleanup %s: %v", userID, err)
			return
		}
		defer conn.Close(context.Background())
		// Удаляем и суффиксы: тесты создают пользователей вида userID + "-other".
		for _, table := range []string{"memories", "sessions"} {
			if _, err := conn.Exec(context.Background(), `DELETE FROM `+table+` WHERE user_id LIKE $1`, userID+"%"); err != nil {
				t.Errorf("cleanup %s: %v", userID, err)
			}
		}
	})
	return st, userID
}

// basisVector возвращает вектор длиной dims с единицей на позиции i.
func basisVector(dims, i int) []float64 {
	vec := make([]float64, dims)
	vec[i] = 1
	return vec
}

func TestMemoriesInsertAndSearch(t *testing.T) {
	st, userID := newTestStore(t)
	ctx := context.Background()
	const dims = 1536 // размерность колонки embedding в init.sql

	contents := []string{"first", "second", "third"}
	ids := make([]int64, len(contents))
	for i, content := range contents {
		id, err := st.InsertMemory(ctx, Memory{
			UserID:  userID,
			Content: content,
			Tags:    []string{"tag-" + content},
		}, basisVector(dims, i))
		if err != nil {
			t.Fatalf("InsertMemory(%s): %v", content, err)
		}
		ids[i] = id
	}
	untaggedID, err := st.InsertMemory(ctx, Memory{UserID: userID, Content: "untagged"}, basisVector(dims, 10))
	if err != nil {
		t.Fatalf("InsertMemory(untagged): %v", err)
	}
	// Воспоминание другого пользователя совпадает с запросом, но не должно попадать в поиск.
	if _, err := st.InsertMemory(ctx, Memory{UserID: userID + "-other", Content: "foreign"}, basisVector(dims, 1)); err != nil {
		t.Fatalf("InsertMemory(foreign): %v", err)
	}

	found, err := st.FindMemoryByContent(ctx, userID, "second")
	if err != nil {
		t.Fatalf("FindMemoryByContent: %v", err)
	}
	if found.ID != ids[1] || found.UserID != userID || found.Content != "second" ||
		len(found.Tags) != 1 || found.Tags[0] != "tag-second" || found.CreatedAt.IsZero() {
		t.Fatalf("found memory = %+v", found)
	}
	if _, err := st.FindMemoryByContent(ctx, userID, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindMemoryByContent(missing) = %v, want ErrNotFound", err)
	}

	// Запрос совпадает с "second"; остальные ортогональны ему и идут в порядке id.
	got, err := st.SearchMemories(ctx, userID, basisVector(dims, 1), len(contents)+1)
	if err != nil {
		t.Fatalf("SearchMemories: %v", err)
	}
	want := []struct {
		id    int64
		score float32
	}{
		{ids[1], 1}, {ids[0], 0}, {ids[2], 0}, {untaggedID, 0},
	}
	if len(got) != len(want) {
		t.Fatalf("len(search) = %d, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].ID != w.id || got[i].Score != w.score {
			t.Errorf("search[%d] = {%d %f}, want {%d %f}", i, got[i].ID, got[i].Score, w.id, w.score)
		}
	}

	limited, err := st.SearchMemories(ctx, userID, basisVector(dims, 1), 1)
	if err != nil {
		t.Fatalf("SearchMemories(limit 1): %v", err)
	}
	if len(limited) != 1 || limited[0].ID != ids[1] {
		t.Fatalf("search with limit 1 = %+v, want only the nearest memory", limited)
	}
}

func TestMemoriesInsertRejectsWrongDimensions(t *testing.T) {
	st, userID := newTestStore(t)

	if _, err := st.InsertMemory(context.Background(), Memory{UserID: userID, Content: "short"}, []float64{1, 0, 0}); err == nil {
		t.Fatal("InsertMemory with 3 dimensions: expected error, got nil")
	}
	if _, err := st.InsertMemory(context.Background(), Memory{UserID: userID, Content: "none"}, nil); err == nil {
		t.Fatal("InsertMemory without embedding: expected error, got nil")
	}
}
