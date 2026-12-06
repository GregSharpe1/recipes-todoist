package app

type regularCover struct {
	ID   string
	Name string
	Path string
}

type regularCoverPicker struct {
	RegularCovers []regularCover
	SelectedCover string
}

var regularCovers = []regularCover{
	{ID: "groceries", Name: "Groceries", Path: "/static/regular-covers/groceries.svg"},
	{ID: "pantry", Name: "Pantry", Path: "/static/regular-covers/pantry.svg"},
	{ID: "freezer", Name: "Freezer", Path: "/static/regular-covers/freezer.svg"},
	{ID: "household", Name: "Household", Path: "/static/regular-covers/household.svg"},
}

func regularCoverFor(id string) regularCover {
	for _, cover := range regularCovers {
		if cover.ID == id {
			return cover
		}
	}
	return regularCovers[0]
}
