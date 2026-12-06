package importers

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type methodTestTransport func(*http.Request) (*http.Response, error)

func (f methodTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestGoustoImportMethodThroughAPIAndFallback(t *testing.T) {
	const source = "https://www.gousto.co.uk/cookbook/recipes/open-steak-sandwich"
	for _, tc := range []struct {
		name      string
		fallback  bool
		missing   bool
		wantSteps []string
	}{
		{"api", false, false, []string{"Preheat the oven & prepare the rolls.", "Cook your steak. Serve with the rolls."}},
		{"html fallback", true, false, []string{"For the steak: Season & fry the steak.", "Rest for 5 minutes.", "To serve: Fill the toasted rolls."}},
		{"api without Method", false, true, nil},
		{"html without Method", true, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hosts []string
			client := &http.Client{Transport: methodTestTransport(func(req *http.Request) (*http.Response, error) {
				hosts = append(hosts, req.URL.Host)
				fixture := "gousto_recipe_api.json"
				if req.URL.Host == "production-api.gousto.co.uk" && tc.fallback {
					return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
				}
				if req.URL.Host == "www.gousto.co.uk" {
					fixture = "gousto_recipe_structured_page.html"
				}
				raw := readMethodFixture(t, fixture)
				if tc.missing {
					raw = strings.NewReplacer(`"cooking_instructions"`, `"ignored_instructions"`, `"recipeInstructions"`, `"ignoredInstructions"`).Replace(raw)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(raw))}, nil
			})}
			registry := NewRegistry(NewGoustoImporter(client))
			recipe, err := registry.Import(context.Background(), ImportRequest{URL: source, TargetServings: 2})
			if err != nil {
				t.Fatal(err)
			}
			wantHosts := []string{"production-api.gousto.co.uk"}
			if tc.fallback {
				wantHosts = append(wantHosts, "www.gousto.co.uk")
			}
			if !slices.Equal(hosts, wantHosts) {
				t.Fatalf("requests = %v, want %v", hosts, wantHosts)
			}
			if !slices.Equal(recipe.Method, tc.wantSteps) ||
				!slices.Equal(recipe.Ingredients, []string{"300g beef steak", "2 ciabatta rolls"}) ||
				recipe.Name != "Open Steak Sandwich" || recipe.SourceURL != source || recipe.SourceName != "Gousto" ||
				recipe.ImageURL != "https://production-media.gousto.co.uk/recipe.jpg" {
				t.Fatalf("unexpected recipe: %+v", recipe)
			}
			var wantWarnings []string
			if tc.missing {
				wantWarnings = []string{"No method was imported; add it manually if needed."}
			}
			if !slices.Equal(recipe.Warnings, wantWarnings) {
				t.Fatalf("Warnings = %#v, want %#v", recipe.Warnings, wantWarnings)
			}
		})
	}
}

func TestBBCImportsFlattenStructuredSections(t *testing.T) {
	page := readMethodFixture(t, "gousto_recipe_structured_page.html")
	want := []string{"For the steak: Season & fry the steak.", "Rest for 5 minutes.", "To serve: Fill the toasted rolls."}
	for name, parse := range map[string]func(string, int) (ImportedRecipe, error){
		"BBC Food": parseBBCFoodHTML, "BBC Good Food": parseBBCGoodFoodHTML,
	} {
		t.Run(name, func(t *testing.T) {
			recipe, err := parse(page, 2)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(recipe.Method, want) {
				t.Fatalf("Method = %#v, want %#v", recipe.Method, want)
			}
		})
	}
}

func readMethodFixture(t *testing.T, file string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
