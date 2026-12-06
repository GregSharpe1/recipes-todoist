package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"todoist-recipes/internal/db"
)

func TestPushRecipeToTodoistSection(t *testing.T) {
	const projectID = "test&project"
	const match = `{"results":[{"id":"section","name":" WEEKLY meals "}],"next_cursor":null}`
	const noMatch = `{"results":[{"id":"other","name":"Tomato Pasta"},{"id":"other2","name":"Weekly Meals Backup"}],"next_cursor":null}`
	t.Setenv("TODOIST_API_TOKEN", "test-token")

	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "recipes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	ctx := context.Background()
	if err := db.EnsureSchema(ctx, database); err != nil {
		t.Fatal(err)
	}
	app := &App{repo: db.NewRepository(database)}
	recipe := Recipe{ID: "pasta", Name: "Tomato Pasta", Ingredients: []string{"pasta", "2 tomatoes", "salt"}}
	if inserted, err := app.insertRecipe(ctx, recipe); err != nil || !inserted {
		t.Fatalf("insert recipe = %v, %v", inserted, err)
	}

	for _, tc := range []struct {
		name         string
		sections     string
		sectionError int
		rejectTask   int
		rejectMeal   int
		inbox        bool
		noSection    bool
		wantCursors  []string
		wantTasks    map[string]string
		wantError    string
	}{
		{
			name: "match on second page", sections: match, wantCursors: []string{"", "second.page"},
			wantTasks: map[string]string{"Tomato Pasta": "section", "2 tomatoes": "", "salt": ""},
		},
		{
			name: "no exact match", sections: noMatch, wantCursors: []string{""},
			wantTasks: map[string]string{"2 tomatoes (Tomato Pasta)": "", "salt (Tomato Pasta)": ""},
		},
		{
			name: "section lookup fails", sectionError: http.StatusServiceUnavailable, wantCursors: []string{""},
			wantTasks: map[string]string{"2 tomatoes (Tomato Pasta)": "", "salt (Tomato Pasta)": ""},
		},
		{
			name: "meal rejected", sections: match, rejectMeal: http.StatusNotFound, wantCursors: []string{""},
			wantTasks: map[string]string{"Tomato Pasta": "section", "2 tomatoes (Tomato Pasta)": "", "salt (Tomato Pasta)": ""},
		},
		{
			name: "fallback when meal creation is uncertain", sections: match, rejectMeal: http.StatusBadGateway, wantCursors: []string{""},
			wantTasks: map[string]string{"Tomato Pasta": "section", "2 tomatoes (Tomato Pasta)": "", "salt (Tomato Pasta)": ""},
		},
		{
			name: "no retry when task creation is uncertain", sections: match, rejectTask: http.StatusBadGateway, wantCursors: []string{""},
			wantTasks: map[string]string{"Tomato Pasta": "section", "2 tomatoes": "", "salt": ""}, wantError: "todoist push failed",
		},
		{
			name: "no section configured", noSection: true,
			wantTasks: map[string]string{"2 tomatoes (Tomato Pasta)": "", "salt (Tomato Pasta)": ""},
		},
		{
			name: "no project uses inbox", inbox: true,
			wantTasks: map[string]string{"2 tomatoes (Tomato Pasta)": "", "salt (Tomato Pasta)": ""},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var sectionLookups int
			tasks := make(map[string]string)
			project := projectID
			if tc.inbox {
				project = ""
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("missing Todoist authorization")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v1/sections":
					call := sectionLookups
					sectionLookups++
					cursor := r.URL.Query().Get("cursor")
					if call >= len(tc.wantCursors) || cursor != tc.wantCursors[call] || r.URL.Query().Get("project_id") != project {
						t.Errorf("unexpected section query: %q", r.URL.RawQuery)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if tc.sectionError != 0 {
						w.WriteHeader(tc.sectionError)
						return
					}
					if len(tc.wantCursors) > 1 && call == 0 {
						fmt.Fprint(w, `{"results":[],"next_cursor":"second.page"}`)
						return
					}
					fmt.Fprint(w, tc.sections)
				case "POST /api/v1/tasks":
					var task map[string]string
					if err := json.NewDecoder(r.Body).Decode(&task); err != nil {
						t.Errorf("decode task: %v", err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					content := task["content"]
					section, hasSection := task["section_id"]
					_, hasParent := task["parent_id"]
					taskProject, hasProject := task["project_id"]
					if taskProject != project || hasProject != (project != "") ||
						hasSection != (section != "") || hasParent {
						t.Errorf("unexpected task payload: %v", task)
					}
					if (content == "2 tomatoes" || content == "salt") && tasks[recipe.Name] != "section" {
						t.Errorf("ingredient without recipe name posted before meal: %v", task)
					}
					if _, exists := tasks[content]; exists {
						t.Errorf("task posted more than once: %q", content)
					}
					tasks[content] = section
					if content == recipe.Name && tc.rejectMeal != 0 {
						w.WriteHeader(tc.rejectMeal)
						return
					}
					if content == "salt" && tc.rejectTask != 0 {
						w.WriteHeader(tc.rejectTask)
						return
					}
					w.WriteHeader(http.StatusOK)
				default:
					t.Errorf("unexpected Todoist request: %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			app.apiBaseURL = server.URL + "/api/v1"
			app.httpClient = server.Client()
			app.projectID = project
			app.sectionName = "Weekly Meals"
			if tc.noSection {
				app.sectionName = ""
			}
			form := url.Values{"selection_mode": {"1"}, "ingredient_idx[]": {"1", "2"}}
			req := httptest.NewRequest(http.MethodPost, "/api/push/"+recipe.ID, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			response := httptest.NewRecorder()
			app.routes().ServeHTTP(response, req)
			location := response.Header().Get("Location")
			wantLocation := "/?notice=ingredients+sent+to+Todoist"
			if tc.wantError != "" {
				wantLocation = "/?error=" + url.QueryEscape(tc.wantError+": todoist status 502: ")
			}
			if response.Code != http.StatusSeeOther || location != wantLocation {
				t.Errorf("push response = %d, %q; want redirect to %q", response.Code, location, wantLocation)
			}
			mu.Lock()
			defer mu.Unlock()
			if sectionLookups != len(tc.wantCursors) || !maps.Equal(tasks, tc.wantTasks) {
				t.Errorf("got %d section lookups and tasks %v; want %d lookups and tasks %v",
					sectionLookups, tasks, len(tc.wantCursors), tc.wantTasks)
			}
		})
	}
}
