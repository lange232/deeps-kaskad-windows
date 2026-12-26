//go:build windows

/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package version

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

func TestExtractCertificateNames(t *testing.T) {
	system32, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	names, err := extractCertificateNames(filepath.Join(system32, "ntoskrnl.exe"))
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range names {
		fmt.Printf("%d: %s\n", i, name)
	}
}

func TestExtractCertificateExtension(t *testing.T) {
	// Windows kernel certificates may omit Certificate Policies. The bundled
	// driver's signing chain contains this Microsoft policy in its intermediate CA.
	path := filepath.Join("..", "installer", "app-route-driver", "ivpn-split-tunnel.sys")
	const want = "1.3.6.1.4.1.311.76.509.1.1"
	policies, err := extractCertificatePolicies(path, policyExtensionOid)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(policies, want) {
		t.Fatalf("certificate policies = %v, want to include %s", policies, want)
	}
}
