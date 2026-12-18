package categories

// SetMaxCategories lowers the guard of the tree endpoint on one handler, so a
// test can reach it without creating thousands of categories.
func (h *Handler) SetMaxCategories(n int) { h.maxCategories = n }
