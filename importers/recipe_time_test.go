package importers

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestJSONLDRecipeTime(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields string
		want   int
	}{
		{"published total", `"totalTime":"PT1H10M","prepTime":"PT10M","cookTime":"PT20M"`, 70},
		{"prep and cook", `"prepTime":"PT30M","cookTime":"PT2H"`, 150},
		{"no cooking needed", `"prepTime":"PT15M","cookTime":"PT0M"`, 15},
		{"malformed total", `"totalTime":{},"prepTime":"PT10M","cookTime":"PT30S"`, 11},
		{"cook time only", `"cookTime":"PT2H"`, 0},
		{"no timing", `"description":"A quick recipe"`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := fmt.Sprintf(`<script type="application/ld+json">
				{"@type":"Recipe","recipeIngredient":["1 onion"],%s}
			</script>`, tc.fields)
			got, ok := parseJSONLDRecipes(page)
			if !ok || got.TimeMinutes != tc.want {
				t.Fatalf("time = %d, parsed = %v; want %d", got.TimeMinutes, ok, tc.want)
			}
		})
	}
}

func TestGoustoRecipeTimeUsesRequestedPortions(t *testing.T) {
	entry := goustoRecipeEntry{
		Ingredients: []goustoRecipeIngredient{{Label: "1 onion"}},
		PrepTimes:   json.RawMessage(`{"for_2":40,"for_4":50}`),
	}
	for servings, want := range map[int]int{0: 40, 2: 40, 4: 50, 5: 0} {
		got, err := buildImportedRecipeFromEntry(entry, servings)
		if err != nil || got.TimeMinutes != want {
			t.Fatalf("%d servings: time = %d, err = %v; want %d", servings, got.TimeMinutes, err, want)
		}
	}
}

func TestBBCGoodFoodRecipeTimeWithPostContent(t *testing.T) {
	const post = `<script id="__POST_CONTENT__">
		{"title":"Pie","ingredients":[{"ingredients":[{"ingredientText":"onion"}]}],
		"cookAndPrepTime":{"preparationMax":1200,"cookingMax":4800,"total":6000}}
	</script>`
	const structured = `<script type="application/ld+json">
		{"@type":"Recipe","recipeIngredient":["onion"],"totalTime":"PT2H"}
	</script>`
	for page, want := range map[string]int{post: 100, post + structured: 120} {
		got, err := parseBBCGoodFoodHTML(page, 2)
		if err != nil || got.TimeMinutes != want {
			t.Fatalf("time = %d, err = %v; want %d", got.TimeMinutes, err, want)
		}
	}
}
