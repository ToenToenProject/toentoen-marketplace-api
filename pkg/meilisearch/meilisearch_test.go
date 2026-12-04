package meilisearch

import "testing"

func TestIndexNamingWithPrefix(t *testing.T) {
	t.Setenv("MEILI_INDEX_PREFIX", "")
	if got := BusinessesIndexName(); got != "businesses" {
		t.Fatalf("expected businesses, got %q", got)
	}
	if got := ProductsIndexName(); got != "products" {
		t.Fatalf("expected products, got %q", got)
	}

	t.Setenv("MEILI_INDEX_PREFIX", "dev_")
	if got := BusinessesIndexName(); got != "dev_businesses" {
		t.Fatalf("expected dev_businesses, got %q", got)
	}
	if got := ProductsIndexName(); got != "dev_products" {
		t.Fatalf("expected dev_products, got %q", got)
	}
}
