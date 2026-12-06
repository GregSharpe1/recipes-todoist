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
	tmpl := template.Must(template.ParseFiles("../../templates/index.html", "../../templates/recipe.html", "../../templates/qr.html"))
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
	if strings.Contains(dashboard, `action="/api/import"`) || strings.Contains(dashboard, `action="/api/recipes?tab=add"`) {
		t.Fatal("dashboard must not contain either recipe form")
	}
	assertContainsInOrder(t, dashboard, `href="/?tab=add">Add Recipe</a>`, `href="/?tab=add">Add your first recipe</a>`)
	addTab := request(httptest.NewRequest(http.MethodGet, "/?tab=add", nil)).Body.String()
	assertContainsInOrder(t, addTab, `href="/?tab=add" aria-current="page"`, `<h2>Add Recipe</h2>`, `action="/api/recipes?tab=add"`)
	importTab := request(httptest.NewRequest(http.MethodGet, "/?tab=import", nil)).Body.String()
	assertContainsInOrder(t, importTab, `href="/?tab=import" aria-current="page"`, `action="/api/import"`)
	if strings.Contains(importTab, `action="/api/recipes`) {
		t.Fatal("import tab must wait for an import before showing the review form")
	}
	assertContainsInOrder(t, importRecipe(""), `href="/?tab=import" aria-current="page"`, "import URL is required", `action="/api/import"`)
	assertContainsInOrder(t, importRecipe(source), "Published servings retained.", `action="/api/recipes?tab=import"`,
		`id="method-builder"`, "Slice &lt;thinly&gt;.</textarea>", "Fry &amp; serve.</textarea>")
	assertContainsInOrder(t, importRecipe("https://example.com/without-method"),
		"Published servings retained.", "No method was imported; add it manually if needed.", `placeholder="Method step"></textarea>`)

	submit := func(tab string, fields ...[2]string) *httptest.ResponseRecorder {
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
		req := httptest.NewRequest(http.MethodPost, "/api/recipes?tab="+tab, body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		return request(req)
	}
	failed := submit("import", [2]string{"source_url", source}, [2]string{"ingredient_name[]", "onion"},
		[2]string{"ingredient_measurement[]", "1"}, [2]string{"method_step[]", "Slice finely."})
	assertContainsInOrder(t, failed.Body.String(), `href="/?tab=import" aria-current="page"`, "recipe name is required",
		`action="/api/recipes?tab=import"`, `aria-label="Ingredient" value="onion"`, `aria-label="Measurement" value="1"`,
		"Slice finely.</textarea>")
	failedAdd := submit("add", [2]string{"name", "Manual recipe"}, [2]string{"method_step[]", "Slice finely."})
	assertContainsInOrder(t, failedAdd.Body.String(), `href="/?tab=add" aria-current="page"`, "at least one ingredient is required",
		`action="/api/recipes?tab=add"`, `value="Manual recipe"`, "Slice finely.</textarea>")

	fields := [][2]string{
		{"name", "Example dish"}, {"source_url", source}, {"ingredient_name[]", "1 onion"},
		{"method_step[]", "Slice finely."}, {"method_step[]", "Fry & serve."},
	}
	if response := submit("import", fields...); response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/?notice=recipe+added" {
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
	assertContainsInOrder(t, page.Body.String(), `class="display-title">Example dish</h1>`, `href="/?edit=`+id+`">Edit</a>`,
		`href="`+source+`">Open Original</a>`, `href="/recipes/`+id+`/qr"`, `>Show QR Code</a>`,
		`action="/api/recipes/`+id+`/delete"`, `>Remove</button>`, `src="/uploads/example.jpg"`,
		"<li>1 onion</li>", "<li>Slice finely.</li>", "<li>Fry &amp; serve.</li>")
	qrPage := request(httptest.NewRequest(http.MethodGet, "/recipes/"+id+"/qr", nil))
	if qrPage.Code != http.StatusOK {
		t.Fatalf("QR page status = %d", qrPage.Code)
	}
	assertContainsInOrder(t, qrPage.Body.String(), `class="display-title">Example dish</h1>`, `src="/qr/`+id+`"`, ">Print</button>")

	dashboard = request(httptest.NewRequest(http.MethodGet, "/?edit="+id, nil)).Body.String()
	assertContainsInOrder(t, dashboard, `href="/recipes/`+id+`">View Recipe</a>`, "</article>",
		`id="edit-modal-`+id+`" data-recipe-edit-modal`, "Slice finely.", "Fry &amp; serve.")
	_, card, _ := strings.Cut(dashboard, `<article class="card">`)
	card, _, _ = strings.Cut(card, "</article>")
	if strings.Count(card, "<a ") != 1 || strings.Count(card, "<button ") != 1 ||
		!strings.Contains(card, ">View Recipe</a>") || !strings.Contains(card, ">Add to Todoist</button>") {
		t.Fatalf("expected only View Recipe and Add to Todoist on the card: %s", card)
	}
	if strings.Contains(card, "Slice finely.") || strings.Contains(card, "Method") {
		t.Fatal("dashboard must not show a Method preview")
	}

	manualSave := submit("add", [2]string{"name", "Manual recipe"}, [2]string{"ingredient_name[]", "1 onion"})
	if manualSave.Code != http.StatusSeeOther || manualSave.Header().Get("Location") != "/?notice=recipe+added" {
		t.Fatalf("manual save = %d, %q", manualSave.Code, manualSave.Header().Get("Location"))
	}
	assertContainsInOrder(t, request(httptest.NewRequest(http.MethodGet, manualSave.Header().Get("Location"), nil)).Body.String(),
		"recipe added", "<h3>Manual recipe</h3>")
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
		strings.Contains(page.Body.String(), "Open Original") || strings.Contains(page.Body.String(), `class="detail-photo"`) {
		t.Fatalf("unexpected empty-Method recipe page: %d %s", page.Code, page.Body.String())
	}
	removed := httptest.NewRecorder()
	routes.ServeHTTP(removed, httptest.NewRequest(http.MethodPost, "/api/recipes/plain/delete", nil))
	if removed.Code != http.StatusSeeOther || removed.Header().Get("Location") != "/?notice=recipe+archived" {
		t.Fatalf("archive = %d, %q", removed.Code, removed.Header().Get("Location"))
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
