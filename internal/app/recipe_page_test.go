package app

import (
	"bytes"
	"context"
	"database/sql"
	"html/template"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"todoist-recipes/importers"
	"todoist-recipes/internal/db"
)

type reviewTestImporter struct{}

func (reviewTestImporter) CanHandle(*url.URL) bool { return true }

func (reviewTestImporter) Import(_ context.Context, req importers.ImportRequest) (importers.ImportedRecipe, error) {
	recipe := importers.ImportedRecipe{
		Name: "Example dish", Ingredients: []string{"1 onion"}, SourceURL: req.URL, SourceName: "Example",
		Warnings: []string{"Published servings retained."},
	}
	if strings.HasSuffix(req.URL, "/with-method") {
		recipe.Method = []string{"Slice <thinly>.", "Fry & serve."}
	}
	return recipe, nil
}

func TestReviewImportedMethodAndOpenRecipePage(t *testing.T) {
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "recipes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.EnsureSchema(context.Background(), database); err != nil {
		t.Fatal(err)
	}
	tmpl := template.Must(template.ParseFiles("../../templates/index.html", "../../templates/recipe.html"))
	app := &App{
		tmpl: tmpl, repo: db.NewRepository(database),
		importerRegistry: importers.NewRegistry(reviewTestImporter{}),
	}
	routes := app.routes()
	request := func(req *http.Request) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		routes.ServeHTTP(recorder, req)
		return recorder
	}
	importRecipe := func(source string) string {
		t.Helper()
		form := url.Values{"import_url": {source}}
		req := httptest.NewRequest(http.MethodPost, "/api/import", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := request(req)
		if response.Code != http.StatusOK {
			t.Fatalf("import status = %d", response.Code)
		}
		return response.Body.String()
	}
	const source = "https://example.com/with-method"
	dashboard := request(httptest.NewRequest(http.MethodGet, "/", nil)).Body.String()
	if strings.Contains(dashboard, `action="/api/import"`) {
		t.Fatal("dashboard must not contain the import form")
	}
	importTab := request(httptest.NewRequest(http.MethodGet, "/?tab=import", nil)).Body.String()
	assertContainsInOrder(t, importTab, `href="/?tab=import" aria-current="page"`, `action="/api/import"`)
	if strings.Contains(importTab, `action="/api/recipes`) {
		t.Fatal("import tab must wait for an import before showing the review form")
	}
	assertContainsInOrder(t, importRecipe(""), "import URL is required", `href="/?tab=import" aria-current="page"`, `action="/api/import"`)
	assertContainsInOrder(t, importRecipe(source), "Published servings retained.", `action="/api/recipes?tab=import"`,
		`id="method-builder"`, "Slice &lt;thinly&gt;.</textarea>", "Fry &amp; serve.</textarea>")
	assertContainsInOrder(t, importRecipe("https://example.com/without-method"),
		"Published servings retained.", "No method was imported; add it manually if needed.", `placeholder="Method step"></textarea>`)

	submit := func(fields ...[2]string) *httptest.ResponseRecorder {
		t.Helper()
		body := new(bytes.Buffer)
		form := multipart.NewWriter(body)
		for _, field := range fields {
			if err := form.WriteField(field[0], field[1]); err != nil {
				t.Fatal(err)
			}
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/recipes?tab=import", body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		return request(req)
	}
	failed := submit([2]string{"source_url", source}, [2]string{"ingredient_name[]", "onion"},
		[2]string{"ingredient_measurement[]", "1"}, [2]string{"method_step[]", "Slice finely."})
	assertContainsInOrder(t, failed.Body.String(), "recipe name is required", `href="/?tab=import" aria-current="page"`,
		`action="/api/recipes?tab=import"`, `aria-label="Ingredient" value="onion"`, `aria-label="Measurement" value="1"`,
		"Slice finely.</textarea>")

	fields := [][2]string{
		{"name", "Example dish"}, {"source_url", source}, {"ingredient_name[]", "1 onion"},
		{"method_step[]", "Slice finely."}, {"method_step[]", "Fry & serve."},
	}
	if response := submit(fields...); response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/?notice=recipe+added" {
		t.Fatalf("save = %d, %q", response.Code, response.Header().Get("Location"))
	}
	recipes, err := app.listRecipes(context.Background())
	if err != nil || len(recipes) != 1 {
		t.Fatalf("saved recipes = %v, %v", recipes, err)
	}
	id := recipes[0].ID
	if err := app.updateRecipeImagePath(context.Background(), id, "/uploads/example.jpg"); err != nil {
		t.Fatal(err)
	}

	page := request(httptest.NewRequest(http.MethodGet, "/recipes/"+id, nil))
	if page.Code != http.StatusOK {
		t.Fatalf("recipe page status = %d", page.Code)
	}
	assertContainsInOrder(t, page.Body.String(), `href="/?edit=`+id+`">Edit</a>`,
		`href="`+source+`">Open Original</a>`, "<h1>Example dish</h1>", `src="/uploads/example.jpg"`,
		"<li>1 onion</li>", "<li>Slice finely.</li>", "<li>Fry &amp; serve.</li>")

	dashboard = request(httptest.NewRequest(http.MethodGet, "/?edit="+id, nil)).Body.String()
	assertContainsInOrder(t, dashboard, `href="/recipes/`+id+`">View Recipe</a>`, "</article>",
		`id="edit-modal-`+id+`" data-recipe-edit-modal`, "Slice finely.", "Fry &amp; serve.")
	_, card, _ := strings.Cut(dashboard, `<article class="card">`)
	card, _, _ = strings.Cut(card, "</article>")
	if strings.Contains(card, "Slice finely.") || strings.Contains(card, "Method") {
		t.Fatal("dashboard must not show a Method preview")
	}
}

func TestRecipePageWithoutMethodAndForInactiveIDs(t *testing.T) {
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "recipes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	ctx := context.Background()
	if err := db.EnsureSchema(ctx, database); err != nil {
		t.Fatal(err)
	}
	app := &App{
		tmpl: template.Must(template.ParseFiles("../../templates/recipe.html")),
		repo: db.NewRepository(database),
	}
	if inserted, err := app.insertRecipe(ctx, Recipe{ID: "plain", Name: "Plain", Ingredients: []string{"1 onion"}}); err != nil || !inserted {
		t.Fatalf("insert = %v, %v", inserted, err)
	}
	routes := app.routes()
	open := func(id string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		routes.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/recipes/"+id, nil))
		return response
	}
	page := open("plain")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "No method recorded") ||
		strings.Contains(page.Body.String(), "Open Original") || strings.Contains(page.Body.String(), "<img") {
		t.Fatalf("unexpected empty-Method recipe page: %d %s", page.Code, page.Body.String())
	}
	if archived, err := app.softDeleteRecipeByID(ctx, "plain"); err != nil || !archived {
		t.Fatalf("archive = %v, %v", archived, err)
	}
	for _, id := range []string{"plain", "missing"} {
		if got := open(id).Code; got != http.StatusNotFound {
			t.Errorf("status for %q = %d, want 404", id, got)
		}
	}
}

func assertContainsInOrder(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		_, after, found := strings.Cut(text, part)
		if !found {
			t.Fatalf("missing or out of order: %q", part)
		}
		text = after
	}
}
