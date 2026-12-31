Feature: The CONNECT ingress, with interception
  The app keeps its normal https address and only sets the proxy, for
  example with HTTPS_PROXY. It sends CONNECT host:port, with the integration
  ID in Proxy-Authorization, and the proxy answers 200. The app then sets up
  TLS inside the tunnel, and the proxy answers it itself, posing as the
  vendor: it shows a certificate for that host, made on the fly and signed
  by the customer's own certificate authority. The certificate authority is written once in the certs section, under a name, with two PEM files; the connect part picks it with cert: <name> (Peter, 2026-11-08). Every
  call inside the tunnel is then handled like a call on any other ingress,
  with hotline.ingress connect (Peter, 2026-10-29).

  Background:
    Given an interception certificate authority named customer in certs, which the connect part picks
    And an app that trusts the interception certificate authority

  Scenario: A call through a tunnel reaches the vendor unchanged
    When the app calls https://api.talon.one through the proxy as integration talon-shop-a
    Then the test vendor got the call over https with its Host, path, query, headers and body unchanged
    And the test vendor never saw Proxy-Authorization
    And the app gets the vendor's status, headers and body unchanged
    And the record says hotline.ingress connect and ID talon-shop-a
    And the record has url.template /v2/customer_sessions/{customerSessionId}
    And client.address is the app's IP address
    And the record holds hotline.app_tls.curve = X25519MLKEM768

  Scenario: A signed call stays valid
    Signed calls, such as AWS calls, are checked by the vendor against the
    exact Host, path, query, body and signed headers the app sent.
    When the app sends a signed call to https://api.talon.one through a tunnel
    Then the test vendor got the same Host, path, query, body and signed headers the app signed

  Scenario: The proxy poses as the host the tunnel names
    When the app opens a tunnel to api.stripe.com:443
    Then the app sees a certificate for api.stripe.com signed by the interception certificate authority
    And it is valid for 24 hours

  Scenario Outline: A host's certificate is ML-DSA where the app accepts it, P-384 elsewhere
    ML-DSA is a signature built to stay safe against a quantum computer.
    Apps that cannot read it get P-384, which the NSA advisory of
    2026-12-02 still accepts, in place of P-256. ML-DSA needs TLS 1.3, and
    is used only under an ML-DSA authority, as an ML-DSA certificate under
    a weaker authority adds nothing (Peter, 2026-12-04).
    Given an interception certificate authority with an <authority>
    And an app that trusts the interception certificate authority
    And the app speaks <versions>
    When the app opens a tunnel to api.stripe.com:443
    Then the app sees a certificate for api.stripe.com signed by the interception certificate authority
    And its key is <leaf>

    Examples:
      | authority                                | versions     | leaf        |
      | ML-DSA-87 key                            | TLS 1.3      | ML-DSA-87   |
      | ML-DSA-44 key                            | TLS 1.3      | ML-DSA-87   |
      | ECDSA P-256 key                          | TLS 1.3      | ECDSA P-384 |
      | ML-DSA-87 key, below an ECDSA P-256 root | TLS 1.3      | ECDSA P-384 |

  Scenario: The tunnel uses the post-quantum key exchange
    See tls-from-apps.feature: this pins X25519MLKEM768 inside a tunnel too.
    Given the app offers only the X25519MLKEM768 key exchange in a tunnel
    When the app opens a tunnel to api.stripe.com:443
    Then the tunnel used X25519MLKEM768

  Scenario: A tunnel falls back to P-384 and nothing weaker
    See tls-from-apps.feature (Peter, 2026-12-31).
    Given the app offers only the P-384 key exchange in a tunnel
    When the app opens a tunnel to api.stripe.com:443
    Then the tunnel used P-384

  Scenario Outline: TLS inside a tunnel that the proxy refuses
    Given <app>
    When the app opens a tunnel to api.stripe.com:443
    Then TLS inside the tunnel fails to set up

    Examples:
      | app                                                     |
      | the app offers only the X25519 key exchange in a tunnel |
      | the app speaks only TLS 1.2                             |

  Scenario: A host's certificate is made once
    Given an interception certificate authority with an ML-DSA-87 key
    And an app that trusts the interception certificate authority
    When the app opens a tunnel to api.stripe.com:443
    And the app opens a tunnel to api.stripe.com:443
    Then the two tunnels show the same certificate

  Scenario Outline: Every host's certificate of one kind uses the same key
    The proxy makes one key of each kind when it starts using a
    certificate authority, and every host's certificate of that kind uses
    it, as mitmproxy does. An app checks a certificate's name, dates and
    signature, never whether another site shares its key. So an app that
    invents host names makes the proxy sign a certificate, not also make a
    key, and a kept ML-DSA-87 certificate takes about 14 KB of memory in place
    of 112 KB (Peter, 2026-12-06).
    Given an interception certificate authority with an <authority>
    And an app that trusts the interception certificate authority
    When the app opens a tunnel to api.stripe.com:443
    And the app opens a tunnel to api.talon.one:443
    Then the two tunnels show certificates for their own hosts with the same <leaf> key

    Examples:
      | authority       | leaf        |
      | ML-DSA-87 key   | ML-DSA-87   |
      | ECDSA P-256 key | ECDSA P-384 |

  Scenario: A host pushed out of its space gets a new certificate
    The proxy keeps up to 4,096 certificates of each kind, one per space,
    and picks a host's space by a hash of its name; a host that lands on
    a taken space pushes the certificate there out. A test sets one space,
    so every host shares it (Peter, 2026-12-06).
    Given the proxy keeps the certificates of 1 host of each kind
    When the app opens a tunnel to api.stripe.com:443
    And the app opens a tunnel to api.talon.one:443
    And the app opens a tunnel to api.stripe.com:443
    Then the first and the third tunnel show different certificates

  Scenario: A host's certificate is made once and reused
    When the app opens two tunnels to api.stripe.com:443
    Then both tunnels show the same certificate

  Scenario Outline: A host's certificate is reused however long its certificate authority lasts
    A new certificate cannot outlast its certificate authority, so making
    one for every handshake in the authority's last hour would gain
    nothing.
    Given an interception certificate authority <valid>
    And an app that trusts the interception certificate authority
    When the app opens two tunnels to api.stripe.com:443
    Then both tunnels show the same certificate

    Examples:
      | valid                   |
      | valid for two years     |
      | that ends in 30 minutes |

  Scenario: Every host is intercepted
    When the app calls https://example.org through the proxy with no ID
    Then the test vendor for example.org got the call
    And the record says hotline.ingress connect and no ID

  Scenario: The integration ID comes from the CONNECT request
    When the app opens a tunnel to api.talon.one:443 as integration talon-shop-a
    And sends a call inside it with Proxy-Authorization for talon-shop-b
    Then the record says hotline.ingress connect and ID talon-shop-a
    And the test vendor never saw Proxy-Authorization

  Scenario: A tunnel still open when the proxy goes idle goes on as before
    The idle config names no integrations, so the tunnel's calls run and
    are recorded under the config before it (Peter, 2026-12-22).
    When the app opens a tunnel to api.talon.one:443 as integration talon-shop-a
    And the proxy goes idle
    And sends a plain HTTP call inside it
    Then the record says hotline.ingress connect and ID talon-shop-a
    And the record has url.template /v2/customer_sessions/{customerSessionId}

  Scenario: A call for another host inside a tunnel is refused
    When the app opens a tunnel to api.talon.one:443 as integration talon-shop-a
    And sends a call inside it with the header "Host: api.stripe.com"
    Then the proxy answers 421 with a Proxy-Status header
    And nothing is sent to any vendor
    And the record is minimal with hotline.ingress connect, http.response.status_code 421 and error.type http_request_error
    And the record has no body sizes

  Scenario Outline: HTTP versions inside the tunnel
    Given the app offers only <version> inside the tunnel
    When the app calls https://api.talon.one through the proxy as integration talon-shop-a
    Then the call inside the tunnel used <version>
    And the record says hotline.ingress connect and ID talon-shop-a

    Examples:
      | version  |
      | HTTP/1.1 |
      | HTTP/2   |

  Scenario: Plain HTTP inside a tunnel
    Some clients also tunnel plain http calls, such as WebSocket libraries
    for ws:// addresses. The proxy tells them from TLS by the first byte and
    handles them like a plain http call on the forward proxy ingress, with
    TLS origination (Peter, 2026-10-29).
    When the app opens a tunnel to api.talon.one:80 as integration talon-shop-a
    And sends a plain HTTP call inside it
    Then the test vendor got the call over https on port 443
    And the record says hotline.ingress connect and ID talon-shop-a

  Scenario: The proxy's handshake with the app is timed once per tunnel
    The proxy's own cost includes setting up TLS with the app, and making
    the host's certificate when needed (Peter, 2026-10-29).
    When the app sends two calls through one tunnel
    Then the first call's trace has an "app tls handshake" span at the start of "hotline call"
    And the second call's trace has no "app tls handshake" span

  Scenario: An app that does not trust the interception certificate authority
    The proxy has read the CONNECT, so it knows the integration and the
    host, and the record tells which app is missing the certificate authority.
    Given an app that does not trust the interception certificate authority
    When the app opens a tunnel to api.talon.one:443 as integration talon-shop-a
    Then TLS inside the tunnel fails to set up
    And nothing is sent to any vendor
    And the record is minimal with hotline.integration.id talon-shop-a, server.address api.talon.one and error.type tls_untrusted_by_app
    And the trace has the spans "hotline call" and "app tls handshake", with status error

  Scenario: The guard against internal addresses still applies
    When the app calls https://10.0.0.5 through the proxy as integration talon-shop-a
    Then the proxy answers 403 with "Proxy-Status: hotline; error=destination_ip_prohibited"
    And nothing is sent to any vendor

  Scenario: CONNECT over a TLS proxy port
    The app reaches the proxy with an https proxy address, so the CONNECT
    request and the integration ID travel encrypted too.
    Given a proxy certificate for the name hotline-proxy from the test certificate authority
    And a config file whose tls part points to its cert and key files
    When the app calls https://api.talon.one through an https proxy address as integration talon-shop-a
    Then the app gets the vendor's status, headers and body unchanged
    And the record says hotline.ingress connect and ID talon-shop-a

  Scenario: Plain HTTP in a tunnel over a TLS proxy port names the port's key exchange
    The call is still inside the app's TLS with the proxy (Peter,
    2026-12-31).
    Given a proxy certificate for the name hotline-proxy from the test certificate authority
    And a config file whose tls part points to its cert and key files
    And an app that trusts the test certificate authority and offers only the P-384 key exchange
    When the app opens a tunnel to api.talon.one:80 as integration talon-shop-a
    And sends a plain HTTP call inside it
    Then the record says hotline.ingress connect and ID talon-shop-a
    And the record holds hotline.app_tls.curve = secp384r1

  Scenario Outline: A CONNECT the proxy refuses
    When an app sends "CONNECT <target>"
    Then the proxy answers 400
    And nothing is sent to any vendor
    And the record is minimal with hotline.ingress connect, http.response.status_code 400 and error.type http_request_error

    Examples:
      | target        |
      | api.talon.one |
      | :443          |
      | .:443         |

  Scenario: CONNECT over HTTP/2
    Over HTTP/2 a tunnel is one stream of a shared connection: the app's
    bytes travel in the stream's request body and the proxy's in its response.
    Inside, it works like a tunnel opened over HTTP/1.1 (Peter, 2026-10-30).
    When the app opens a tunnel to api.talon.one:443 as integration talon-shop-a over HTTP/2
    And sends a call inside it with Proxy-Authorization for talon-shop-b
    Then the app gets the vendor's status, headers and body unchanged
    And the record says hotline.ingress connect and ID talon-shop-a
    And client.address is the app's IP address
    And the test vendor never saw Proxy-Authorization

  Scenario: Many tunnels share one HTTP/2 connection
    When the app opens two tunnels to api.stripe.com:443 over one HTTP/2 connection
    Then both tunnels show the same certificate

  Scenario: Plain HTTP inside a tunnel opened over HTTP/2
    When the app opens a tunnel to api.talon.one:80 as integration talon-shop-a over HTTP/2
    And sends a plain HTTP call inside it
    Then the test vendor got the call over https on port 443
    And the record says hotline.ingress connect and ID talon-shop-a

  Scenario: A CONNECT over HTTP/2 the proxy refuses
    When an app sends "CONNECT api.talon.one" over plain HTTP/2
    Then the proxy answers 400
    And nothing is sent to any vendor
    And the record is minimal with hotline.ingress connect, http.response.status_code 400 and error.type http_request_error

  Scenario Outline: Stopping the proxy closes a tunnel the app has not used yet
    Given the app has opened a tunnel to api.talon.one:80 <over> and sent nothing in it
    When the proxy stops
    Then the tunnel is closed

    Examples:
      | over          |
      | over HTTP/1.1 |
      | over HTTP/2   |

  Scenario: A reload that adds the integration of an open tunnel applies to its next call
    The tunnel keeps the ID its CONNECT had. Whose it is, the config in use says.
    Given an interception certificate authority named customer in certs, which the connect part picks
    And an app that trusts the interception certificate authority
    When the app opens a tunnel to api.talon.one:443 as integration talon-shop-b
    And the app calls the vendor in the tunnel
    And the config file changes so that talon-shop-b also uses Talon.One
    And the proxy is told to reload
    And the app calls the vendor in the tunnel
    Then record 1 has no url.template
    And record 2 has url.template /v2/customer_sessions/{customerSessionId}

  Scenario: Stopping the proxy closes an HTTP/2 tunnel after its calls
    The proxy lets calls in flight finish, then closes the tunnel, which
    ends its stream, so the HTTP/2 connection can close too.
    Given the app has opened a tunnel to api.talon.one:443 as integration talon-shop-a over HTTP/2
    And sends a call inside it with the header "Host: api.talon.one"
    When the proxy stops
    Then the tunnel is closed

  Scenario: A renewed certificate authority is used without a restart
    Given the app has opened a tunnel to api.stripe.com:443
    When the files of the certificate authority named customer are replaced with a second certificate authority
    And the proxy checks its files
    And the app opens a tunnel to api.stripe.com:443
    Then the app sees a certificate for api.stripe.com signed by the second certificate authority

  Scenario Outline: A renewed certificate authority brings new keys
    Given an interception certificate authority with an <first> key
    And an app that trusts the interception certificate authority
    And the app speaks TLS 1.3
    And the app has opened a tunnel to api.stripe.com:443
    When the files of the certificate authority named customer are replaced with a second certificate authority with an <second> key
    And the proxy checks its files
    And the app opens a tunnel to api.talon.one:443
    Then the two tunnels show certificates with different keys
    And its key is <leaf>

    Examples:
      | first       | second      | leaf        |
      | ECDSA P-256 | ECDSA P-256 | ECDSA P-384 |
      | ML-DSA-87   | ML-DSA-87   | ML-DSA-87   |
      | ML-DSA-87   | ECDSA P-256 | ECDSA P-384 |

  Scenario Outline: A bad certificate authority stops the proxy at start
    Given <problem>
    When the proxy loads the config
    Then the config is refused with a message naming the problem

    Examples:
      | problem                                                            |
      | the connect part cert is not a certificate authority's certificate |
      | the connect part key does not belong to its certificate            |
      | the connect part certificate authority has already expired         |
      | the connect part has a cert file but no key file                   |
      | the connect part names the cert "missing", which is not in certs   |
      | a certificate authority is written with no files                   |
      | the connect part names no cert                                     |

  Scenario: A cert nothing signs with need not be a certificate authority
    Whether a cert may sign is checked where it is used (Peter, 2026-11-13).
    Given a cert that nothing signs with is not a certificate authority
    When the proxy loads the config
    Then it is accepted

  Scenario: A certificate authority is written once and used by name
    Given an interception certificate authority named customer in certs, which the connect part picks
    When the proxy starts
    Then the proxy is running

  Scenario Outline: A certificate authority with a weak key gets a warning
    Apps trust the authority, so whoever breaks its key can pose as any
    vendor. The NSA advisory of 2026-12-02 put 256-bit elliptic curves in
    doubt. The proxy still starts, as public issuers do not offer ML-DSA
    authorities yet (Peter, 2026-12-04).
    Given an interception certificate authority with an <kind> key
    When the proxy starts
    Then the proxy is running
    And the proxy logged a warning <with> "connect", "<kind>" and "could be forged"

    Examples:
      | kind        | with    |
      | ECDSA P-256 | with    |
      | ECDSA P-384 | with no |

  Scenario: A certificate authority valid for more than a year gets a warning
    Given an interception certificate authority valid for two years
    When the proxy starts
    Then the proxy logs a warning that the interception certificate authority is valid for more than a year
