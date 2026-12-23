Feature: The SOCKS5 ingress
  Some apps and tools reach the internet through a SOCKS5 proxy rather than
  an HTTP proxy: Go's net/http with HTTPS_PROXY=socks5h://..., curl,
  Python, ssh -D. SOCKS5 (RFC 1928) is a short binary greeting in which
  the app names a host and port; after it, the connection carries the
  app's own bytes to that host, as a CONNECT tunnel does (Peter,
  2026-12-09).

  After the greeting the proxy handles the connection as the capture
  ingress does: the listener's ports list says which ports are read as
  calls, TLS or else plain HTTP, and every other port is relayed
  untouched, so a database or SSH connection keeps working (Q1). The
  integration is the user name of SOCKS5's sign-in when the config knows
  it, else the listener's own integration setting, else not-passed (Q2,
  Q6). The part and the
  records are called socks5 (Q3).

  Background:
    Given a certificate authority named customer in certs
    And the socks5 listener picks it
    And an app that trusts the interception certificate authority

  Rule: Calls through SOCKS5 are handled like any other call

    Scenario: A call by host name reaches the vendor unchanged
      When the app asks the socks5 listener for api.talon.one:443 and names api.talon.one in the handshake
      And the app sends its call
      Then the test vendor got the call over https with its Host, path, query, headers and body unchanged
      And the record says hotline.ingress socks5 and ID not-passed

    Scenario: A call by address takes the site name from the handshake
      When the app asks the socks5 listener for the address of api.stripe.com:443 and names api.stripe.com in the handshake
      Then the app sees a certificate for api.stripe.com signed by the interception certificate authority

    Scenario: A handshake with no site name uses the address asked for
      When the app asks the socks5 listener for the address of api.talon.one:443 and names no site in the handshake
      Then the app sees a certificate for the IP api.talon.one signed by the interception certificate authority
      When the app sends its call
      Then the proxy connected to the address of api.talon.one
      And the record says hotline.ingress socks5 and ID not-passed

    Scenario: A plain HTTP call to port 80 is served like any other call
      When the app asks the socks5 listener for api.talon.one:80 and sends a plain HTTP call inside it
      Then the test vendor got the call over https on port 443
      And the record says hotline.ingress socks5 and ID not-passed

    Scenario: A plain HTTP call to an address names its site in the Host header
      An app with a socks5:// URL looks the name up itself and sends only
      the address. The Host header still names the site, so the proxy
      reads the call and dials that name (Peter, 2026-12-09).
      When the app asks the socks5 listener for the address of api.talon.one:80 and sends a plain HTTP call inside it
      Then the test vendor got the call over https on port 443
      And the record says hotline.ingress socks5 and ID not-passed

    Scenario: The Host header, not the address, says where a plain call goes
      The proxy dials the name in the Host header, so a call to the address
      of one vendor that names another reaches the one it names.
      When the app asks the socks5 listener for the address of api.stripe.com:80 and sends a plain HTTP call for api.talon.one inside it
      Then the test vendor for api.talon.one got the call

    Scenario: A plain HTTP call to an address that names no site is refused
      When the app asks the socks5 listener for the address of api.talon.one:80 and sends a plain HTTP call for no site inside it
      Then the proxy answers 421 with a Proxy-Status header
      And nothing is sent to any vendor

    Scenario: A plain HTTP call for another site in a tunnel asked by name is refused
      The app named the site itself, so a call must name the same one.
      When the app asks the socks5 listener for api.talon.one:80 and sends a plain HTTP call for api.stripe.com inside it
      Then the proxy answers 421 with a Proxy-Status header
      And nothing is sent to any vendor
      And the record is minimal with hotline.ingress socks5, http.response.status_code 421 and error.type http_request_error

    Scenario: A plain HTTP call to an address that names a site in passthrough is refused
      The proxy has already started reading the call, and never reads a
      site in passthrough, so it answers 421 as for a call on the wrong
      connection.
      Given the socks5 listener lists pinned.example.com in passthrough
      When the app asks the socks5 listener for the address of api.talon.one:80 and sends a plain HTTP call for pinned.example.com inside it
      Then the proxy answers 421 with a Proxy-Status header
      And nothing is sent to any vendor
      And the record is minimal with hotline.ingress socks5, http.response.status_code 421 and error.type http_request_error

    Scenario: A Go app reaches a vendor with a socks5h proxy URL
      Go's net/http takes a SOCKS5 proxy URL in HTTPS_PROXY, so an app needs
      no change to use the listener; this is how the shop example runs.
      When a Go app calls api.talon.one through the socks5 listener signed in as talon-shop-a
      Then the record says hotline.ingress socks5 and ID talon-shop-a

    Scenario: An ECH handshake is answered as the outer name, so the app retries without
      A SOCKS5 listener has no list of ECH outer names to relay.
      When the app asks the socks5 listener for api.talon.one:443 with ECH and the outer name ech.example.net
      Then the app's TLS setup fails because the proxy answered as the outer name ech.example.net and offered no ECH keys
      And the socks5 record has hotline.ingress socks5, server.address ech.example.net and error.type ech_rejected

    Scenario: A fake ECH marker is intercepted like any call
      When the app asks the socks5 listener for api.talon.one:443 as Chrome, with a fake ECH marker
      And the app sends its call
      Then the test vendor got the call over https with its Host, path, query, headers and body unchanged
      And the record says hotline.ingress socks5 and ID not-passed

  Rule: The user name of the sign-in names the integration

    Scenario: A known user name is the integration
      When the app asks the socks5 listener for api.talon.one:443 signed in as talon-shop-a and names api.talon.one in the handshake
      And the app sends its call
      Then the record says hotline.ingress socks5 and ID talon-shop-a

    Scenario: Without a sign-in the listener's integration is used
      Given the socks5 listener picks it with integration "talon-shop-a"
      When the app asks the socks5 listener for api.talon.one:443 and names api.talon.one in the handshake
      And the app sends its call
      Then the record says hotline.ingress socks5 and ID talon-shop-a

    Scenario Outline: An unknown user name gets the listener's integration
      Also one that looks like an ID of a control plane, when the proxy asks none.
      Given the socks5 listener picks it with integration "talon-shop-a"
      When the app asks the socks5 listener for api.talon.one:443 signed in as <name> and names api.talon.one in the handshake
      And the app sends its call
      Then the record says hotline.ingress socks5 and ID talon-shop-a

      Examples:
        | name                                 |
        | nobody                               |
        | 019b4c1e-7d0a-7c3e-9a51-0d6c1f2e3a4b |

    Scenario: An unknown user name is not-passed when the listener names no integration, as on CONNECT
      When the app asks the socks5 listener for api.talon.one:443 signed in as nobody and names api.talon.one in the handshake
      And the app sends its call
      Then the record says hotline.ingress socks5 and ID not-passed

    Scenario: A greeting that fails after the sign-in is recorded under the user name
      When the app asks the socks5 listener to bind a port for api.talon.one:443 signed in as talon-shop-a
      Then the socks5 listener answers "command not supported"
      And the socks5 record has hotline.integration.id talon-shop-a and error.type socks5_command_unsupported

    Scenario: Proxy-Authorization inside the call is ignored
      When the app asks the socks5 listener for api.talon.one:443 signed in as talon-shop-a and names api.talon.one in the handshake
      And the app sends its call with Proxy-Authorization for talon-shop-b
      Then the record says hotline.ingress socks5 and ID talon-shop-a
      And the test vendor never saw Proxy-Authorization

  Rule: Ports not on the list, and hosts in passthrough, are relayed untouched

    Scenario: A database connection is relayed untouched, with a short record
      Given pinned.example.com on port 5432 answers "R" to what it gets
      When the app asks the socks5 listener for pinned.example.com:5432 and sends "startup"
      Then the app gets "R" back
      And pinned.example.com got "startup"
      And the socks5 record has hotline.ingress socks5, server.address pinned.example.com, hotline.intercept.mode passthrough and hotline.intercept.reason tcp

    Scenario: A server that speaks first is reached at once
      Given pinned.example.com on port 22 greets with "SSH-2.0-test", then answers "ok" to what it gets
      When the app asks the socks5 listener for pinned.example.com:22 and waits for "SSH-2.0-test", then sends "SSH-2.0-app"
      Then the app gets "ok" back
      And the socks5 record has hotline.ingress socks5, server.address pinned.example.com and hotline.intercept.reason tcp

    Scenario: A port on the list is read as calls
      Given the socks5 listener has ports 443 and 8443
      When the app asks the socks5 listener for api.talon.one:8443 and names api.talon.one in the handshake
      And the app sends its call with the header "Host: api.talon.one:8443"
      Then the test vendor got the call over https on port 8443

    Scenario: A host in passthrough is relayed by its name
      Given the socks5 listener lists pinned.example.com in passthrough
      When the app asks the socks5 listener for the address of pinned.example.com:443 and names pinned.example.com in the handshake
      Then the proxy dialed pinned.example.com by its name, never the address the app chose
      And the vendor's own certificate reaches the app, not one from the interception certificate authority
      When the app closes its connections
      Then the socks5 record has hotline.ingress socks5, server.address pinned.example.com, hotline.intercept.mode passthrough and hotline.intercept.reason passthrough

    Scenario: A plain HTTP call to a host in passthrough is relayed untouched
      Given the socks5 listener lists pinned.example.com in passthrough
      And pinned.example.com on port 80 answers "HTTP/1.1 204 No Content" to what it gets
      When the app asks the socks5 listener for pinned.example.com:80 and sends "GET / HTTP/1.1"
      Then the app gets "HTTP/1.1 204 No Content" back
      And the socks5 record has hotline.ingress socks5, server.address pinned.example.com and hotline.intercept.reason passthrough

    Scenario: An internal address is refused
      When the app asks the socks5 listener for [::1]:6379 and sends "PING"
      Then the app gets "" back
      And the socks5 record has hotline.ingress socks5, server.address ::1 and error.type destination_ip_prohibited

  Rule: Connections that cannot be served are recorded

    Scenario: An app that does not trust the certificate authority
      Given an app that does not trust the interception certificate authority
      When the app asks the socks5 listener for api.talon.one:443 and names api.talon.one in the handshake
      Then TLS inside the tunnel fails to set up
      And nothing is sent to any vendor
      And the socks5 record has hotline.integration.id not-passed, server.address api.talon.one and error.type tls_untrusted_by_app

    Scenario: A plain HTTP call whose first bytes come in two writes is still served
      The proxy waits for a whole method before it decides (Q7).
      When the app asks the socks5 listener for api.talon.one:80 and sends a plain HTTP call inside it in two writes
      Then the test vendor got the call over https on port 443

    Scenario: Stopping the proxy while it waits for the rest of a method makes no record
      When the app asks the socks5 listener for api.talon.one:80, sends "GE", then waits
      Then the proxy stops
      And no record is sent

    Scenario: HTTP/2 without TLS is not served, as on every ingress
      When the app asks the socks5 listener for api.talon.one:80 and sends "PRI * HTTP/2.0"
      Then the app gets "" back
      And the socks5 record has hotline.ingress socks5, server.address api.talon.one and error.type not_http

    Scenario: Bytes that are neither TLS nor HTTP on a read port are refused
      When the app asks the socks5 listener for api.talon.one:80 and sends "PING"
      Then the app gets "" back
      And the socks5 record has hotline.ingress socks5, server.address api.talon.one and error.type not_http
      And nothing is sent to any vendor

    Scenario Outline: Only the SOCKS5 command that reaches a host over TCP is taken
      When the app asks the socks5 listener to <command> api.talon.one:443
      Then the socks5 listener answers "command not supported"
      And the socks5 record has hotline.ingress socks5, server.address api.talon.one and error.type socks5_command_unsupported

      Examples:
        | command             |
        | bind a port for     |
        | relay UDP datagrams |

    Scenario: An app that offers no way to sign in the proxy takes is refused
      When the app offers the socks5 listener only GSSAPI to sign in
      Then the socks5 listener answers "no acceptable methods"
      And the socks5 record has hotline.ingress socks5 and error.type socks5_method_unsupported

    Scenario Outline: A greeting that is not SOCKS5 is closed and recorded
      When the app sends the socks5 listener <greeting>
      Then the tunnel is closed
      And the socks5 record has hotline.ingress socks5 and error.type not_socks5

      Examples:
        | greeting                                     |
        | a SOCKS4 greeting                            |
        | a greeting that offers no methods            |
        | a greeting cut short                         |
        | a sign-in cut short                          |
        | a sign-in of another version                 |
        | a sign-in with an empty user name            |
        | a request cut short                          |
        | a request of another version                 |
        | a request for an unknown kind of address     |
        | a request for a host name of 0 bytes         |
        | a request for a host name that is not one    |
        | a request for port 0                         |
        | a request cut inside its address             |
        | a request cut inside its port                |

    Scenario: Stopping the proxy does not wait for a slow greeting, nor record it
      A greeting cut by the proxy stopping is not the app's mistake.
      When the app sends the socks5 listener the start of a greeting, then waits
      Then the proxy stops
      And no record is sent

    Scenario: An app that closes before sending anything makes no record
      When the app opens the socks5 listener and closes it without sending anything
      Then no record is sent

    Scenario: An app that sends nothing after the greeting makes no record
      When the app asks the socks5 listener for api.talon.one:443 and closes it before sending anything
      Then no record is sent

  Rule: The socks5 listener is checked with the config

    Scenario Outline: A wrong socks5 listener is refused
      Given the socks5 listener <setting>
      When the proxy loads the config
      Then the proxy refuses the config, saying <problem>

      Examples:
        | setting                                        | problem                                                                                   |
        | names no cert                                  | listener socks5: socks5 needs a cert, as cert: name, on it or on the listener             |
        | lists a passthrough pattern that is not a name | listener socks5: socks5: passthrough "api.*.com" must be a host name or "*." and a suffix |
        | has ports 0                                    | listener socks5: socks5: port 0 must be from 1 to 65535                                   |
        | also has a connect part                        | listener socks5: transparent, capture and socks5 each need a listener of their own        |
        | has protocol tcp                               | listener socks5: protocol tcp is only for transparent and capture listeners               |

    Scenario: A renewed certificate authority is used without a restart
      Given the app has asked the socks5 listener for api.talon.one:443 and named api.talon.one in the handshake
      When the files of the certificate authority named customer are replaced with a second certificate authority
      And the proxy checks its files
      And the app asks the socks5 listener for api.talon.one:443 and names api.talon.one in the handshake
      Then the app sees a certificate for api.talon.one signed by the second certificate authority
