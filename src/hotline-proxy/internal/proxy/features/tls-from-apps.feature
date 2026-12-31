Feature: TLS from apps to the proxy
  With the tls part set, the app opens TLS to the proxy and sends the same
  request inside it, with the full vendor address in the request line. The
  proxy shows its own certificate, read from the cert and key files; it
  never makes one of its own. The proxy port then accepts only TLS, version
  1.3 or higher, over HTTP/1.1 or HTTP/2 (see host-header.feature). Client certificates (mutual TLS) come later
  (Peter, 2026-10-28).

  Background:
    Given a proxy certificate for the name hotline-proxy from the test certificate authority
    And a config file whose tls part points to its cert and key files

  Scenario: A call over TLS reaches the vendor
    Given an app that trusts the test certificate authority
    When the app sends its call over TLS to the proxy
    Then the vendor gets the call over https
    And the app gets the vendor's status, headers and body unchanged
    And the record says hotline.ingress forward_proxy and ID talon-shop-a

  Scenario: Both legs use the post-quantum key exchange
    X25519MLKEM768 mixes today's key exchange with ML-KEM, which is built
    to stay safe against a quantum computer, so recorded traffic cannot be
    decrypted later. Go offers it by default; this pins it, so a change to
    the proxy's TLS settings cannot drop it unseen (Peter, 2026-12-04).
    Given an app that trusts the test certificate authority and offers only the X25519MLKEM768 key exchange
    And a vendor that accepts only the X25519MLKEM768 key exchange
    When the app sends its call over TLS to the proxy
    Then the vendor gets the call over https
    And the app's connection to the proxy used X25519MLKEM768

  Scenario: The handshake with the app is timed on the first call of each connection
    The proxy's own cost includes setting up TLS with the app (Peter,
    2026-10-29). Later calls on the same connection skip it, like any phase
    that did not happen.
    Given an app that trusts the test certificate authority
    When the app sends two calls on one TLS connection
    Then the first call's trace has an "app tls handshake" span at the start of "hotline call"
    And the second call's trace has no "app tls handshake" span

  Scenario: The proxy shows its one certificate whatever name the app asks for
    When an app opens TLS to the proxy asking for the name api.talon.one
    Then the proxy shows its own certificate

  Scenario: The proxy port accepts only TLS
    When an app sends its call to the proxy port without TLS
    Then the app gets 400
    And nothing is sent to any vendor
    And no record is sent

  Scenario Outline: A connection that fails to set up TLS is not a call
    Given <app>
    When the app sends its call over TLS to the proxy
    Then the TLS setup fails
    And nothing is sent to any vendor
    And no record is sent

    Examples:
      | app                                                       |
      | an app that does not trust the test certificate authority |
      | an app that allows only TLS 1.1                           |
      | an app that allows only TLS 1.2                           |

  Scenario: The proxy accepts TLS 1.3 and nothing older
    TLS 1.2 cannot use a post-quantum key exchange, so traffic recorded
    today could be read later. Every TLS connection of the proxy needs TLS
    1.3 or higher (Peter, 2026-12-31).
    Given an app that trusts the test certificate authority and allows only TLS 1.3
    When the app sends its call over TLS to the proxy
    Then the app gets the vendor's status, headers and body unchanged
    And the connection used TLS 1.3

  Scenario Outline: Key exchanges the proxy accepts from an app
    The mixed ML-KEM exchanges come first, then plain P-384 as the only
    fallback, since 256-bit elliptic curves are in doubt (Peter, 2026-12-31).
    The record names it in hotline.app_tls.curve, by its IANA name, so a
    fallback to P-384 can be counted (Peter, 2026-12-31).
    Given an app that trusts the test certificate authority and offers only the <exchange> key exchange
    When the app sends its call over TLS to the proxy
    Then the vendor gets the call over https
    And the app's connection to the proxy used <exchange>
    And the record holds hotline.app_tls.curve = <name>

    Examples:
      | exchange           | name               |
      | X25519MLKEM768     | X25519MLKEM768     |
      | SecP256r1MLKEM768  | SecP256r1MLKEM768  |
      | SecP384r1MLKEM1024 | SecP384r1MLKEM1024 |
      | P-384              | secp384r1          |

  Scenario Outline: Key exchanges the proxy refuses from an app
    Given an app that trusts the test certificate authority and offers only the <exchange> key exchange
    When the app sends its call over TLS to the proxy
    Then the TLS setup fails
    And nothing is sent to any vendor

    Examples:
      | exchange |
      | X25519   |
      | P-256    |

  Scenario Outline: Key exchanges the proxy accepts from a vendor
    The record names it in the standard tls.curve.
    Given an app that trusts the test certificate authority
    And a vendor that accepts only the <exchange> key exchange
    When the app sends its call over TLS to the proxy
    Then the vendor gets the call over https
    And the record holds tls.curve = <name>

    Examples:
      | exchange           | name               |
      | X25519MLKEM768     | X25519MLKEM768     |
      | SecP256r1MLKEM768  | SecP256r1MLKEM768  |
      | SecP384r1MLKEM1024 | SecP384r1MLKEM1024 |
      | P-384              | secp384r1          |

  Scenario: A minimal record names both key exchanges too
    Given an app that trusts the test certificate authority and offers only the P-384 key exchange
    And a vendor that accepts only the P-384 key exchange
    And a not-passed call with the built-in settings
    When the app sends its call over TLS to the proxy
    Then the record holds hotline.app_tls.curve = secp384r1
    And the record holds tls.curve = secp384r1

  Scenario Outline: A vendor the proxy refuses
    Given an app that trusts the test certificate authority
    And <vendor>
    When the app sends its call over TLS to the proxy
    Then the app gets 502 with "Proxy-Status: hotline; error=tls_protocol_error"
    And the record's error.type is tls_protocol_error

    Examples:
      | vendor                                             |
      | a vendor that accepts only the X25519 key exchange |
      | a vendor that accepts only the P-256 key exchange  |
      | a vendor that speaks only TLS 1.2                  |

  Scenario Outline: A bad certificate stops the proxy at start
    Given <problem>
    When the proxy loads the config
    Then the config is refused with a message naming the problem

    Examples:
      | problem                                      |
      | the cert file does not exist                 |
      | the key file holds no key                    |
      | the key does not belong to the certificate   |
      | the certificate has already expired          |
      | the tls part has a cert file but no key file |

  Scenario: A renewed certificate is used without a restart
    Given an app that trusts the test certificate authority
    And the app has a connection open to the proxy
    When the cert and key files are replaced with a second certificate
    And the proxy checks its files
    Then a new connection gets the second certificate
    And the open connection still takes calls

  Scenario: A reload with the same certificate keeps it
    Given an app that trusts the test certificate authority
    And the proxy is running
    When the proxy is told to reload
    Then a new connection still gets the first certificate
    And the proxy does not log that a new TLS certificate is in use

  Scenario: A broken renewal keeps the old certificate
    Given an app that trusts the test certificate authority
    And the proxy is running
    When the key file is replaced with a key that does not belong to the certificate
    And the proxy checks its files
    Then a new connection still gets the first certificate
    And the proxy logs a warning that the reload failed, naming cert app

  Scenario: Stopping the proxy does not wait for an app halfway through TLS setup
    The setup ends when the proxy stops, as the setup inside a tunnel
    already does (Peter, 2026-12-08, Q31).
    When an app opens a connection to the proxy and sends nothing yet
    Then the proxy stops
