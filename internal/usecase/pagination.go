package usecase

import (
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// The page size of a listing: defaultPageSize when none is asked, and at most
// maxPageSize.
const (
	defaultPageSize = 10
	maxPageSize     = 100
)

// normalizePagination returns params with the page at least 1 and the page
// size between 1 and maxPageSize, defaultPageSize when none is asked.
func normalizePagination(params domain.PaginationParams) domain.PaginationParams {
	if params.Page < 1 {
		params.Page = 1
	}
	if params.PageSize < 1 {
		params.PageSize = defaultPageSize
	}
	if params.PageSize > maxPageSize {
		params.PageSize = maxPageSize
	}
	return params
}
