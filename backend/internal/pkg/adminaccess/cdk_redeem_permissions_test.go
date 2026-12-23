//go:build unit

package adminaccess

import "testing"

func TestCDKRedeemPermissionsRegisteredAndEnforced(t *testing.T) {
	readPolicy := Policy{GlobalPermissions: []string{"cdk_redeem.config.read"}}
	if err := ValidatePolicy(readPolicy); err != nil {
		t.Fatalf("unexpected read policy error: %v", err)
	}
	if !RouteAllowed(readPolicy, "GET", "/api/v1/admin/cdk-redeem/config") {
		t.Fatal("read permission must allow GET /cdk-redeem/config")
	}
	if RouteAllowed(readPolicy, "PUT", "/api/v1/admin/cdk-redeem/config") ||
		RouteAllowed(readPolicy, "POST", "/api/v1/admin/cdk-redeem/test") {
		t.Fatal("read permission must not allow write/test routes")
	}

	writePolicy := Policy{GlobalPermissions: []string{"cdk_redeem.config.write"}}
	if err := ValidatePolicy(writePolicy); err != nil {
		t.Fatalf("unexpected write policy error: %v", err)
	}
	if !RouteAllowed(writePolicy, "PUT", "/api/v1/admin/cdk-redeem/config") ||
		!RouteAllowed(writePolicy, "POST", "/api/v1/admin/cdk-redeem/test") {
		t.Fatal("write permission must allow PUT /cdk-redeem/config and POST /cdk-redeem/test")
	}
	if RouteAllowed(writePolicy, "GET", "/api/v1/admin/cdk-redeem/config") {
		t.Fatal("write permission must not implicitly grant GET /cdk-redeem/config")
	}
}
