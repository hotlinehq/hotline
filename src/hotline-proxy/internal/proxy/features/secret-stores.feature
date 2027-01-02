Feature: Secret stores, with OpenBao
  A secret store is a program that keeps secrets and hands them out only to
  who may have them. OpenBao is the first kind the proxy knows (Peter,
  2027-01-01). The config names each store under secretStores, with its
  address and how the proxy logs in, and every secret says where it comes
  from: a file, an environment variable or a store. A store can also issue
  certificates, so the key that vouches for them never leaves it (Peter,
  2027-01-01, a hard requirement): the proxy makes a key of its own, sends
  its public half and the name, and gets a certificate back. The proxy talks
  to each store itself.

  Background:
    Given the proxy's clock is a test clock, so a wait of minutes passes at once
    And an OpenBao named main
    And an app that trusts the authorities of OpenBao main

  Rule: The proxy reads secrets from a store

    Scenario: A secret header of an exporter
      Given OpenBao main keeps the token first-token
      And the exporter's Authorization header is the token kept in main
      When the app sends GET /orders
      Then the exporter is sent the Authorization first-token

    Scenario: A certificate and its key, shown to apps
      Given OpenBao main keeps the certificate and key the proxy port shows
      And an app that trusts the test certificate authority
      When the app sends its call over TLS to the proxy
      Then the proxy shows its own certificate

    Scenario: A secret that changed in the store is used within a minute, with no restart
      Given OpenBao main keeps the token first-token
      And the exporter's Authorization header is the token kept in main
      When the app sends GET /orders
      And the exporter is sent the Authorization first-token
      And OpenBao main keeps the token second-token
      And a minute passes and the proxy looks for changes
      And the app sends GET /orders
      Then the exporter is sent the Authorization second-token

    Scenario: A proxy that starts while the store is down waits for it
      Given OpenBao main keeps the token first-token
      And the exporter's Authorization header is the token kept in main
      And OpenBao main is down
      When the proxy loads the config
      Then the proxy waits for a secret store, naming main
      When OpenBao main is back
      And the proxy tries to start again
      And the app sends GET /orders
      Then the exporter is sent the Authorization first-token

    Scenario: A running proxy keeps its secrets while the store is down, also over a reload
      Given OpenBao main keeps the token first-token
      And the exporter's Authorization header is the token kept in main
      When the app sends GET /orders
      And OpenBao main is down
      And the config is changed and reloaded
      And the app sends GET /orders
      Then the proxy logs that the config was reloaded
      And the exporter is sent the Authorization first-token

    Scenario: A store named in a new config while it is down is used once it is back
      When the app sends GET /orders
      And OpenBao main keeps the token first-token
      And the exporter's Authorization header is the token kept in main
      And OpenBao main is down
      And the config is changed and reloaded
      Then the proxy logs a warning that the reload failed, naming main
      When OpenBao main is back
      And a minute passes and the proxy looks for changes
      And the app sends GET /orders
      Then the exporter is sent the Authorization first-token

    Scenario: A secret that is not in the store stops the proxy
      Given the exporter's Authorization header is the token kept in main
      When the proxy loads the config
      Then the config is refused with a message naming "Authorization", "the secret store main has nothing at" and "hotline/otlp"

    Scenario: A store that does not take the login stops the proxy
      Given OpenBao main keeps the token first-token
      And the exporter's Authorization header is the token kept in main
      And the token the proxy logs in to OpenBao main with is wrong
      When the proxy loads the config
      Then the config is refused with a message naming "the secret store main" and "permission denied"

    Scenario: The key of a certificate authority is never read from a store
      A certificate authority is a key whose job is to vouch for other keys.
      Peter, 2027-01-01, a hard requirement: it never leaves the store.
      Given an interception certificate authority named customer in certs, which the connect part picks
      And OpenBao main keeps that certificate authority, and certs reads it from there
      When the proxy loads the config
      Then the config is refused with a message naming "customer", "may not be read from a secret store" and "issued"

  Rule: A store issues the certificates for the sites apps call

    Scenario: The app sees a certificate that the store issued
      Given the sites role of OpenBao main issues the certificates apps see
      When the app opens a tunnel to api.stripe.com:443
      Then the app sees a certificate for api.stripe.com issued by OpenBao main
      And its key is ECDSA P-384

    Scenario: A call through a tunnel under an issued certificate
      Given the sites role of OpenBao main issues the certificates apps see
      When the app calls https://api.talon.one through the proxy as integration talon-shop-a
      Then the app gets the vendor's status, headers and body unchanged

    Scenario: A vendor named by its address
      Given the sites role of OpenBao main issues the certificates apps see
      When the app opens a tunnel to 10.1.2.3:443
      Then TLS inside the tunnel is set up

    Scenario: The store is asked once for each site
      Given the sites role of OpenBao main issues the certificates apps see
      When the app opens two tunnels to api.stripe.com:443
      Then both tunnels show the same certificate
      And OpenBao main was asked for 1 certificate

    Scenario: A certificate is issued again before it ends
      Given the sites role of OpenBao main issues the certificates apps see
      When the app opens a tunnel to api.stripe.com:443
      And 23 hours and 30 minutes pass
      And the app opens a tunnel to api.stripe.com:443
      Then OpenBao main was asked for 2 certificates

    Scenario: A certificate that is still good is shown on while the store is down
      Given the sites role of OpenBao main issues the certificates apps see
      When the app opens a tunnel to api.stripe.com:443
      And OpenBao main is down
      And 23 hours and 30 minutes pass
      And the app opens two tunnels to api.stripe.com:443
      Then all tunnels show the same certificate

    Scenario Outline: The fallback signs while the store is down, and the store again once it is back
      Given an interception certificate authority named customer in certs, which the connect part picks
      And an OpenBao named second
      And an app that trusts the authorities of OpenBao main, OpenBao second and customer
      And the sites role of OpenBao main issues the certificates apps see, with the fallback <fallback>
      And OpenBao main is down
      When the app opens a tunnel to api.stripe.com:443
      Then the app sees a certificate for api.stripe.com <signed by>
      When OpenBao main is back
      And 10 seconds pass
      And the app opens a tunnel to api.stripe.com:443
      Then the app sees a certificate for api.stripe.com issued by OpenBao main

      Examples:
        | fallback                        | signed by                                             |
        | customer                        | signed by the interception certificate authority      |
        | the sites role of second        | issued by OpenBao second                              |

    Scenario: When the second store is down too, the file behind it signs
      Given an interception certificate authority named customer in certs, which the connect part picks
      And an OpenBao named second
      And an app that trusts the authorities of OpenBao main, OpenBao second and customer
      And the sites role of OpenBao main issues the certificates apps see, with the fallback the sites role of second, then customer
      And OpenBao main is down
      And OpenBao second is down
      When the app opens a tunnel to api.stripe.com:443
      Then the app sees a certificate for api.stripe.com signed by the interception certificate authority

    Scenario: With no fallback, apps get no certificate while the store is down
      Given the sites role of OpenBao main issues the certificates apps see
      And the proxy has started
      And OpenBao main is down
      When the app opens a tunnel to api.stripe.com:443
      Then TLS inside the tunnel fails to set up
      And the proxy logged a warning with "trouble with a secret store" and "secret_store=main"

    Scenario: With no fallback, the proxy says so at start
      Given the sites role of OpenBao main issues the certificates apps see
      When the proxy starts
      Then the proxy logged a warning with "sites" and "fallback"

    Scenario: With no fallback, a proxy that starts while the store is down waits for it
      Given the sites role of OpenBao main issues the certificates apps see
      And OpenBao main is down
      When the proxy loads the config
      Then the proxy waits for a secret store, naming main

    Scenario: A store that says no is not down, so the fallback does not sign
      A role is the store's list of what it may issue. Signing with the
      fallback what the store refuses would get around that list.
      Given an interception certificate authority named customer in certs, which the connect part picks
      And an app that trusts the authorities of OpenBao main and customer
      And the sites role of OpenBao main issues certificates only for names ending in .example
      And the sites role of OpenBao main issues the certificates apps see, with the fallback customer
      When the app opens a tunnel to api.stripe.com:443
      And the app opens a tunnel to api.stripe.com:443
      Then TLS inside the tunnel fails to set up
      And the proxy logged a warning with "gives no certificate for a site", "api.stripe.com" and "not allowed by this role"
      And OpenBao main was asked for 1 certificate

    Scenario Outline: A certificate that does not fit is not shown
      Given the sites role of OpenBao main issues certificates <that do not fit>
      And the sites role of OpenBao main issues the certificates apps see
      When the app opens a tunnel to api.stripe.com:443
      Then TLS inside the tunnel fails to set up
      And the proxy logged a warning with "gives no certificate for a site" and "does not fit"

      Examples:
        | that do not fit                       |
        | for another name                      |
        | that are certificate authorities      |
        | that have already ended               |
        | that are for another key              |
        | that are empty                        |
        | that are no certificates              |

    Scenario: A role that does not exist gives no certificates
      Given the nowhere role of OpenBao main issues the certificates apps see
      When the app opens a tunnel to api.stripe.com:443
      Then TLS inside the tunnel fails to set up
      And the proxy logged a warning with "gives no certificate for a site" and "unknown role"

    Scenario: A reload moves from a file to the store at once
      Given an interception certificate authority named customer in certs, which the connect part picks
      And an app that trusts the authorities of OpenBao main and customer
      When the app opens a tunnel to api.stripe.com:443
      And the sites role of OpenBao main issues the certificates apps see
      And the config is changed and reloaded
      And the app opens a tunnel to api.stripe.com:443
      Then the app sees a certificate for api.stripe.com issued by OpenBao main

    Scenario: A login that was revoked is made again
      Given the sites role of OpenBao main issues the certificates apps see
      And the proxy has started
      And OpenBao main no longer knows the proxy's login
      When the app opens a tunnel to api.stripe.com:443
      Then TLS inside the tunnel fails to set up
      When OpenBao main knows it again
      And 10 seconds pass
      And the app opens a tunnel to api.stripe.com:443
      Then the app sees a certificate for api.stripe.com issued by OpenBao main

    Scenario: A reload gives the proxy another login, for certificates too
      Given the sites role of OpenBao main issues the certificates apps see
      When the app opens a tunnel to api.stripe.com:443
      And the proxy is given another token to log in to OpenBao main with, and the old one is revoked
      And the config is changed and reloaded
      And the app opens a tunnel to api.talon.one:443
      Then the app sees a certificate for api.talon.one issued by OpenBao main

    Scenario: A reload tells that the login is over, though only certificates need it
      Given the sites role of OpenBao main issues the certificates apps see
      And the token the proxy logs in to OpenBao main with ends in half an hour
      And the proxy has started
      When an hour passes on the proxy's clock
      And the config is changed and reloaded
      Then the proxy logs a warning that the reload failed, naming main

    Scenario: A reload during an outage changes other settings, and certificates wait for their store
      Given the sites role of OpenBao main issues the certificates apps see
      And the proxy has started
      And OpenBao main is down
      When the app opens a tunnel to api.stripe.com:443
      And the config is changed and reloaded
      Then the proxy logs that the config was reloaded
      When OpenBao main is back
      And 10 seconds pass
      And the app opens a tunnel to api.stripe.com:443
      Then the app sees a certificate for api.stripe.com issued by OpenBao main

    Scenario: The expiry metric tells of the authority on this machine, the fallback's
      Given a fake OTLP receiver for the proxy's own telemetry
      And an interception certificate authority named customer in certs, which the connect part picks
      And the sites role of OpenBao main issues the certificates apps see, with the fallback customer
      When the proxy starts
      Then hotline.certificate.not_after is that certificate authority's expiry for hotline.certificate.use proxy.connect

    Scenario: Without an authority on this machine, no expiry of one is told
      Given a fake OTLP receiver for the proxy's own telemetry
      And the sites role of OpenBao main issues the certificates apps see
      When the proxy starts
      Then hotline.certificate.not_after is not reported

  Rule: A store vouches for the keys that sign the ledger

    The proxy makes the key that signs its records itself, a new one every
    hour, and a store issues its certificate. The role must put the policy
    of batch signing in it, or verify would refuse the batches.

    Scenario: The store issues the hourly key's certificate
      Given the records role of OpenBao main vouches for the hourly keys
      When the app sends GET /orders
      And 10 seconds pass
      Then the newest batch is signed, with a certificate issued by OpenBao main
      And hotline.batch.signature checks out with the key of the batch certificate it points to

    Scenario: The fallback vouches while the store is down
      Given an ECDSA P-384 certificate authority named batches in certs
      And the records role of OpenBao main vouches for the hourly keys, with the fallback batches
      And OpenBao main is down
      When the app sends GET /orders
      And 10 seconds pass
      Then the batch record's certificate is signed by the batches authority

    Scenario: The next hour's key gets a certificate of its own
      Given the records role of OpenBao main vouches for the hourly keys
      When the app sends GET /orders
      And 10 seconds pass
      And an hour passes on the proxy's clock
      And the app sends GET /orders every 10 seconds until the batches are signed with 2 certificates
      Then the newest batch is signed, with a certificate issued by OpenBao main

    Scenario: A proxy without calls gets a certificate for the next key too
      Given the records role of OpenBao main vouches for the hourly keys
      And the proxy has started
      When an hour passes on the proxy's clock
      Then OpenBao main has issued certificates for 2 hourly keys

    Scenario: A certificate shorter than an hour is replaced before it ends
      Given the records role of OpenBao main gives certificates 30 minutes at most
      And the records role of OpenBao main vouches for the hourly keys
      When the app sends GET /orders
      And 10 seconds pass
      And 25 minutes pass
      And the app sends GET /orders every 10 seconds until the batches are signed with 2 certificates
      Then the newest batch is signed, with a certificate issued by OpenBao main

    Scenario: While the store is down with no fallback, the key before signs on until its certificate ends
      Given the records role of OpenBao main vouches for the hourly keys
      When the app sends GET /orders
      And 10 seconds pass
      And OpenBao main is down
      And an hour passes on the proxy's clock
      And the app sends GET /orders
      And 10 seconds pass
      Then the newest batch is signed, with a certificate issued by OpenBao main
      And the batches are signed with 1 certificate
      And the proxy logs a warning that there is no new key to sign with, naming records
      When 3 hours pass
      And the app sends GET /orders
      And 10 seconds pass
      Then the newest batch cannot be signed, so it is let go
      And it logged that warning once
      When OpenBao main is back
      And the app sends GET /orders every 10 seconds until the batches are signed with 2 certificates
      Then the newest batch is signed, with a certificate issued by OpenBao main

    Scenario Outline: A certificate that does not fit vouches for nothing
      Given the records role of OpenBao main issues certificates <that do not fit>
      And the records role of OpenBao main vouches for the hourly keys
      When the app sends GET /orders
      And 10 seconds pass
      Then the newest batch cannot be signed, so it is let go
      And the proxy logged a warning with "no new key to sign the ledger with" and "<problem>"
      And the record's tls.server.hash.sha256 is the fingerprint of the vendor's certificate

      Examples:
        | that do not fit                          | problem                    |
        | without the policy of batch signing      | lacks the policy           |
        | that are certificate authorities         | is a certificate authority |
        | that have already ended                  | not valid now              |
        | that are for another key                 | another key                |
        | that are empty                           | it is empty                |
        | that are no certificates                 | does not fit               |
