package main

import (
	"net/http/httptest"
	"testing"
)

func newSelfCanonicalV4MarketplaceServer(t *testing.T, instanceID, resourceName string) *httptest.Server {
	return newV4MarketplaceServer(t, instanceID, resourceName, true, nil, nil)
}
