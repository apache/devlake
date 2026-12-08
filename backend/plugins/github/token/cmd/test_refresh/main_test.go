/*
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testPEM(t *testing.T) (string, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate key: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	return string(pemBytes), key
}

// TestCreateJWTToleratesClockDrift checks the JWT against GitHub's rules
// (iat not in the future, exp at most 10 minutes ahead) as seen by a
// GitHub server whose clock is behind the host's by a few seconds.
func TestCreateJWTToleratesClockDrift(t *testing.T) {
	pemData, key := testPEM(t)

	before := time.Now().Unix()
	signed, err := createJWT("12345", pemData)
	if err != nil {
		t.Fatalf("createJWT returned error: %v", err)
	}

	claims := jwt.MapClaims{}
	_, err = jwt.ParseWithClaims(signed, claims, func(*jwt.Token) (interface{}, error) {
		return &key.PublicKey, nil
	}, jwt.WithoutClaimsValidation())
	if err != nil {
		t.Fatalf("failed to parse JWT: %v", err)
	}

	iat := int64(claims["iat"].(float64))
	exp := int64(claims["exp"].(float64))
	if claims["iss"] != "12345" {
		t.Errorf("iss = %v, want 12345", claims["iss"])
	}

	const hostAheadBy = 2 // seconds
	githubNow := before - hostAheadBy

	if exp > githubNow+10*60 {
		t.Errorf("exp is %ds ahead of GitHub's clock; GitHub rejects anything over 600s ('exp' too far in the future)", exp-githubNow)
	}
	if iat > githubNow {
		t.Errorf("iat is %ds ahead of GitHub's clock; GitHub rejects an iat in the future", iat-githubNow)
	}
}
