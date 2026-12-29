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

package utils

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestResolvePort(t *testing.T) {
	port, err := ResolvePort("80", "https")
	if err != nil {
		t.Error(err)
	}
	if port != "80" {
		t.Errorf("Expected %s, Got %s", "80", port)
	}
	port, err = ResolvePort("", "http")
	if err != nil {
		t.Error(err)
	}
	if port != "80" {
		t.Errorf("Expected %s, Got %s", "80", port)
	}
	_, err = ResolvePort("", "rabbitmq")
	if err == nil {
		t.Errorf("Expected error %s, Got nil", "schema not found")
	}
	_, err = ResolvePort("", "")
	if err == nil {
		t.Errorf("Expected error %s, Got nil", "you should provide at least one of port or schema")
	}
}

func TestCheckNetworkClosesConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()

	host, port, _ := net.SplitHostPort(listener.Addr().String())
	if err := CheckNetwork(host, port, time.Second); err != nil {
		t.Fatal(err)
	}

	var conn net.Conn
	select {
	case conn = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("CheckNetwork did not connect")
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("Expected the connection opened by CheckNetwork to be closed, Got %v", err)
	}
}
