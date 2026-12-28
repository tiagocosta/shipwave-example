package handlers

import (
	"net/http"
	"strconv"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// pageResponse is a page of a listing.
type pageResponse[T any] struct {
	Items      []T   `json:"items"`
	TotalItems int64 `json:"total_items"`
	Page       int   `json:"page"`
	PageSize   int   `json:"page_size"`
	TotalPages int   `json:"total_pages"`
}

// toPageResponse is the response of a page of the domain, each item made by
// convert. No items is [], never null.
func toPageResponse[T, R any](result *domain.PaginatedResult[T], convert func(*T) R) pageResponse[R] {
	items := make([]R, len(result.Items))
	for i := range result.Items {
		items[i] = convert(&result.Items[i])
	}
	return pageResponse[R]{
		Items:      items,
		TotalItems: result.TotalItems,
		Page:       result.Page,
		PageSize:   result.PageSize,
		TotalPages: result.TotalPages,
	}
}

// pageQuery reads ?page= and ?page_size=. One not given is 0, so the usecase
// uses its default; one that is not a positive integer is ErrInvalidPage
// (400).
func pageQuery(r *http.Request) (domain.PaginationParams, error) {
	query := r.URL.Query()
	page, err := pageParam(query.Get("page"))
	if err != nil {
		return domain.PaginationParams{}, err
	}
	pageSize, err := pageParam(query.Get("page_size"))
	if err != nil {
		return domain.PaginationParams{}, err
	}
	return domain.PaginationParams{Page: page, PageSize: pageSize}, nil
}

// pageParam reads page or page_size: 0 when it is not given.
func pageParam(value string) (int, error) {
	if value == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return 0, ErrInvalidPage
	}
	return n, nil
}
