Feature: The capture ingress
  On a Mac, a small helper (a system extension, built in its own project,
  hotline-macos-capture) picks out the connections of the apps named in the
  --capture flag and hands each one to the proxy as a CONNECT to where
  the app really called, with three headers: Hotline-Capture with the
  version, and the process number and program path of the app. The tunnel
  then carries the app's own bytes, so the proxy serves it like an
  intercepted connection: it reads the site name from the TLS handshake,
  shows a certificate for it signed by the capture certificate authority, and handles
  each call inside like any other call, with hotline.ingress capture
  (Peter, 2026-11-10).

  The extension sends its CONNECT to a socket file of its own,
  the capture listener, which only the proxy's user and root can open; the
  extension runs as root. The proxy believes the capture headers only
  there. On the proxy port they are ignored (Peter, 2026-11-12). The
  socket file has its own certificate authority and passthrough list, so Hotline on a Mac
  can take captured connections only, with no port open. The tests need no
  Mac: the test extension is a program that sends the same CONNECT to the
  socket file.

  Background:
    Given an interception certificate authority named customer in certs, which the connect part picks
    And the capture listener is a socket file, whose certificate authority is customer too
    And an app that trusts the interception certificate authority

  Rule: Captured calls are handled like any other call

    Scenario: A call reaches the vendor unchanged, and the record names the program
      When the extension opens a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app names api.talon.one in the handshake
      And the app sends its call
      Then the test vendor got the call over https with its Host, path, query, headers and body unchanged
      And the record says hotline.ingress capture and ID not-passed
      And the record says the program is process 4242 at "/usr/bin/curl"

    Scenario: The extension names the address, and the certificate names the site in the handshake
      When the extension opens a captured tunnel to the address of api.stripe.com:443 for process 4242 at "/usr/bin/curl" and the app names api.stripe.com in the handshake
      Then the app sees a certificate for api.stripe.com signed by the interception certificate authority

    Scenario: The port in the CONNECT decides where the proxy connects
      Given the capture listener has http ports 443 and 8443
      When the extension opens a captured tunnel to api.talon.one:8443 for process 4242 at "/usr/bin/curl" and the app names api.talon.one in the handshake
      And the app sends its call with the header "Host: api.talon.one:8443"
      Then the test vendor got the call over https on port 8443

    Scenario: A handshake with no site name uses the address in the CONNECT
      When the extension opens a captured tunnel to the address of api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app names no site in the handshake
      Then the app sees a certificate for the IP api.talon.one signed by the interception certificate authority
      When the app sends its call
      Then the proxy connected to the address of api.talon.one
      And the record says hotline.ingress capture and ID not-passed

  Rule: Hosts in passthrough are relayed untouched

    Scenario: A captured call to a host in the capture listener passthrough is relayed by its name
      Given the capture listener lists pinned.example.com in passthrough
      When the extension opens a captured tunnel to the address of pinned.example.com:443 for process 4242 at "/usr/bin/curl" and the app names pinned.example.com in the handshake
      Then the proxy dialed pinned.example.com by its name, never the address the app chose
      And the vendor's own certificate reaches the app, not one from the interception certificate authority
      When the app closes its connections
      Then the capture record has hotline.ingress capture, server.address pinned.example.com, hotline.intercept.mode passthrough, hotline.intercept.reason passthrough, process.pid 4242 and process.executable.path /usr/bin/curl

    Scenario: A listed host is relayed even when the handshake names no site
      The address in the CONNECT stands in for the site name, and it is
      checked against the list too, so a pinned app is never intercepted.
      Given the capture listener lists pinned.example.com in passthrough
      When the extension opens a captured tunnel to pinned.example.com:443 for process 4242 at "/usr/bin/curl" and the app names no site in the handshake
      Then the proxy dialed pinned.example.com by its name, never the address the app chose
      And the vendor's own certificate reaches the app, not one from the interception certificate authority
      When the app closes its connections
      Then the capture record has hotline.ingress capture, server.address pinned.example.com, hotline.intercept.mode passthrough and hotline.intercept.reason passthrough

    Scenario: A host in the connect part passthrough only is intercepted when captured
      Given the connect part lists pinned.example.com in passthrough
      When the extension opens a captured tunnel to pinned.example.com:443 for process 4242 at "/usr/bin/curl" and the app names pinned.example.com in the handshake
      And the app sends its call
      Then the record says hotline.ingress capture and ID not-passed

    Scenario Outline: An ordinary tunnel to a host in the connect part passthrough is relayed
      A name may end in a dot, the root of DNS: it is the same site, and is
      read without the dot, in the tunnel and in the list alike.
      Given the connect part lists <listed> in passthrough
      And the app also trusts the vendors' own certificate authority
      When the app opens a tunnel to <host>:443
      Then the vendor's own certificate reaches the app, not one from the interception certificate authority
      When the app closes its connections
      Then the capture record has hotline.ingress connect, server.address pinned.example.com, hotline.intercept.mode passthrough and hotline.intercept.reason passthrough

      Examples:
        | listed              | host                |
        | *.example.com       | pinned.example.com  |
        | pinned.example.com  | pinned.example.com. |
        | *.example.com       | pinned.example.com. |
        | pinned.example.com. | pinned.example.com  |

    Scenario: A captured call to a listed host written with a final dot is relayed
      Given the capture listener lists pinned.example.com in passthrough
      When the extension opens a captured tunnel to pinned.example.com.:443 for process 4242 at "/usr/bin/curl" and the app names no site in the handshake
      Then the vendor's own certificate reaches the app, not one from the interception certificate authority
      When the app closes its connections
      Then the capture record has hotline.ingress capture, server.address pinned.example.com, hotline.intercept.mode passthrough and hotline.intercept.reason passthrough

    Scenario: A passthrough pattern that is not a name is refused
      Given the connect part lists a passthrough pattern that is not a name or a *. suffix
      When the proxy loads the config
      Then the config is refused with a message naming the problem

  Rule: Connections that cannot be intercepted are recorded with the program

    Scenario: An app that does not trust the certificate authority
      Given an app that does not trust the interception certificate authority
      When the extension opens a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app names api.talon.one in the handshake
      Then TLS inside the tunnel fails to set up
      And nothing is sent to any vendor
      And the capture record has hotline.integration.id not-passed, server.address api.talon.one, error.type tls_untrusted_by_app, process.pid 4242 and process.executable.path /usr/bin/curl
      And the trace has the spans "hotline call" and "app tls handshake", with status error


  Rule: The capture listener says which ports are read as calls; every other port is relayed as tcp
    The extension hands over every outgoing connection of a captured app,
    on any port. Like a mode in HAProxy, the config says how each is
    handled, by the port the app called, instead of the proxy guessing
    (Peter, 2026-11-13). On an http port, the default 80 and 443, the
    proxy reads calls: TLS, or else plain HTTP. On any other port it
    relays the bytes untouched, at once, so a server that speaks first,
    such as SSH, just works.

    Scenario: A plain HTTP call to port 80 is served like any other call
      When the extension opens a captured tunnel to api.talon.one:80 for process 4242 at "/usr/bin/curl" and the app sends a plain HTTP call inside it
      Then the test vendor got the call over https on port 443
      And the record says hotline.ingress capture and ID not-passed
      And the record says the program is process 4242 at "/usr/bin/curl"

    Scenario: A plain HTTP call to an address names its site in the Host header
      When the extension opens a captured tunnel to the address of api.talon.one:80 for process 4242 at "/usr/bin/curl" and the app sends a plain HTTP call inside it
      Then the test vendor got the call over https on port 443
      And the record says hotline.ingress capture and ID not-passed

    Scenario: A port listed in http is read as calls
      Given the capture listener has http ports 80, 443 and 8080
      When the extension opens a captured tunnel to api.talon.one:8080 for process 4242 at "/usr/bin/curl" and the app sends a plain HTTP call inside it
      Then the record says hotline.ingress capture and ID not-passed

    Scenario: A plain HTTP call to a host in the capture listener passthrough is relayed untouched
      Given the capture listener lists pinned.example.com in passthrough
      And pinned.example.com on port 80 answers "HTTP/1.1 204 No Content" to what it gets
      When the extension opens a captured tunnel to pinned.example.com:80 for process 4242 at "/usr/bin/curl" and the app sends "GET / HTTP/1.1"
      Then the app gets "HTTP/1.1 204 No Content" back
      And pinned.example.com got "GET / HTTP/1.1"
      And the capture record has hotline.ingress capture, server.address pinned.example.com, hotline.intercept.mode passthrough, hotline.intercept.reason passthrough and process.pid 4242

    Scenario: A connection to a tcp port is relayed untouched
      Such as a Redis or database connection.
      Given pinned.example.com on port 6379 answers "+PONG" to what it gets
      When the extension opens a captured tunnel to pinned.example.com:6379 for process 4242 at "/usr/bin/redis-cli" and the app sends "PING"
      Then the app gets "+PONG" back
      And pinned.example.com got "PING"
      And the capture record has hotline.ingress capture, server.address pinned.example.com, hotline.intercept.mode passthrough, hotline.intercept.reason tcp and process.pid 4242

    Scenario: A server that speaks first on a tcp port is reached at once
      SSH and mail servers send a greeting before the app sends anything.
      Given pinned.example.com on port 22 greets with "SSH-2.0-test", then answers "ok" to what it gets
      When the extension opens a captured tunnel to pinned.example.com:22 for process 4242 at "/usr/bin/ssh" and the app waits for "SSH-2.0-test", then sends "SSH-2.0-app"
      Then the app gets "ok" back
      And pinned.example.com got "SSH-2.0-app"
      And the capture record has hotline.ingress capture, server.address pinned.example.com, hotline.intercept.mode passthrough, hotline.intercept.reason tcp and process.pid 4242

    Scenario: With no http ports, port 443 is relayed untouched too
      Given the capture listener has no http ports
      And pinned.example.com on port 443 answers "+PONG" to what it gets
      When the extension opens a captured tunnel to pinned.example.com:443 for process 4242 at "/usr/bin/redis-cli" and the app sends "PING"
      Then the app gets "+PONG" back
      And the capture record has hotline.ingress capture, server.address pinned.example.com, hotline.intercept.mode passthrough and hotline.intercept.reason tcp

    Scenario: Bytes that are neither TLS nor HTTP on an http port are refused
      A wrong port list then shows in the records instead of being hidden.
      When the extension opens a captured tunnel to api.talon.one:80 for process 4242 at "/usr/bin/redis-cli" and the app sends "PING"
      Then the app gets "" back
      And the capture record has hotline.ingress capture, server.address api.talon.one, error.type not_http and process.pid 4242
      And nothing is sent to any vendor

    Scenario: A program that closes before sending anything makes no record
      Like the extension's own check that the proxy is there, a connection
      that carried nothing is no call.
      When the extension opens a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app closes it before sending anything
      Then no record is sent

    Scenario: Stopping the proxy does not wait for a program that has sent nothing
      When the extension opens a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app sends nothing yet
      Then the proxy stops within half a second
      And no record is sent

    Scenario: A relay whose lookup answers as the proxy stops is recorded, not dropped
      A name lookup can answer just as the stop begins. It is then too late
      to connect, so the proxy closes the tunnel and records why.
      Given pinned.example.com on port 6379 answers "+PONG" to what it gets
      And the lookup of pinned.example.com holds its answer
      When the extension opens a captured tunnel to pinned.example.com:6379 for process 4242 at "/usr/bin/redis-cli" and the app sends nothing yet
      And the proxy starts stopping
      And the lookup of pinned.example.com answers
      Then the tunnel is closed
      And the capture record has hotline.ingress capture, server.address pinned.example.com, hotline.intercept.reason tcp and error.type destination_unavailable

    Scenario Outline: An http port that is not a port is refused
      Given the capture listener has http ports <ports>
      When the proxy loads the config
      Then the proxy refuses the config, saying <problem>

      Examples:
        | ports | problem                                                       |
        | 0     | listener capture: capture: port 0 must be from 1 to 65535     |
        | 70000 | listener capture: capture: port 70000 must be from 1 to 65535 |

  Rule: The capture headers are not trusted

    Scenario Outline: Capture headers that are not usable are refused
      When the extension sends a CONNECT to api.talon.one:443 with <headers>
      Then the proxy answers 400 with a Proxy-Status header
      And the record says hotline.ingress capture and ID not-passed

      Examples:
        | headers                                        |
        | an unknown capture version                     |
        | capture version 1, from before the socket file |
        | a process number that is not a number          |
        | process number 0                               |
        | the capture header twice                       |
        | two process numbers                            |
        | a program path over 4096 bytes                 |

    Scenario: Capture headers on the proxy port are ignored
      Only the socket file is for captured connections, so no other program
      on this machine, and nothing forwarded to the proxy port, can name a
      program.
      When a program on this machine opens a tunnel on the proxy port to api.talon.one:443 with the capture headers for process 4242 at "/usr/bin/curl"
      And the app sends its call
      Then the record says hotline.ingress connect and ID not-passed
      And the record names no program

    Scenario: A CONNECT with a port that is not usable is refused
      When the extension sends a CONNECT to api.talon.one:0 with good capture headers
      Then the proxy answers 400 with a Proxy-Status header
      And the record says hotline.ingress capture and ID not-passed
      And nothing is sent to any vendor

    Scenario: Only CONNECT is taken on the capture socket
      When a program sends GET http://api.talon.one/ on the capture socket
      Then the proxy answers 405 with a Proxy-Status header
      And nothing is sent to any vendor

  Rule: The socket file belongs to the proxy

    Scenario: Only the proxy's own user can open the socket file
      When the proxy starts
      Then the capture socket file can be read and written by its owner only

    Scenario: A socket file left by an earlier run is replaced
      Given a socket file nobody listens on is left at the capture path
      When the extension opens a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app names api.talon.one in the handshake
      And the app sends its call
      Then the record says hotline.ingress capture and ID not-passed

    Scenario: A capture path another program listens on stops the proxy from starting
      Given another program listens on the capture path
      When the proxy loads the config
      Then the proxy refuses the config, saying listener capture

    Scenario: A plain file at the capture path is left alone
      Given a plain file is at the capture path
      When the proxy loads the config
      Then the proxy refuses the config, saying is not a socket file, so the proxy leaves it
      And the plain file at the capture path is unchanged

    Scenario: A capture path whose folder cannot be made stops the proxy from starting
      Given a plain file is where the capture path's folder should be
      When the proxy loads the config
      Then the proxy refuses the config, saying listener capture

    Scenario: A renewed certificate authority is used without a restart
      Given the extension has opened a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app names api.talon.one in the handshake
      When the files of the certificate authority named customer are replaced with a second certificate authority
      And the proxy checks its files
      And the extension opens a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app names api.talon.one in the handshake
      Then the app sees a certificate for api.talon.one signed by the second certificate authority

    Scenario: A socket file the config no longer has keeps working until a restart
      Given the proxy starts
      When the config file drops the capture listener
      And the proxy checks its files
      And the extension opens a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app names api.talon.one in the handshake
      And the app sends its call
      Then the proxy logs a warning that listener capture needs a restart
      And the record says hotline.ingress capture and ID not-passed

    Scenario: The socket file is removed at stop
      When the proxy starts
      And the proxy stops
      Then there is no file at the capture path

  Rule: The capture listener is checked with the config

    Scenario Outline: A wrong capture listener is refused
      Given the capture listener <setting>
      When the proxy loads the config
      Then the proxy refuses the config, saying <problem>

      Examples:
        | setting                                        | problem                                                                                     |
        | names no cert                                  | listener capture: capture needs a cert, as cert: name, on it or on the listener             |
        | names a cert that is not in certs              | listener capture: capture names the cert gone, which is not in certs                        |
        | lists a passthrough pattern that is not a name | listener capture: capture: passthrough "api.*.com" must be a host name or "*." and a suffix |
        | is a path of 120 bytes                         | listener capture: the path is longer than 103 bytes                                         |
        | is a relative path                             | listener capture: a socket file must be an absolute path or start with ~/                   |

    Scenario: A path starting with ~/ is in the home folder
      Given the capture listener is ~/hotline/capture.sock
      When the proxy starts
      Then the capture socket is at hotline/capture.sock in the home folder

  Rule: Hotline can take captured connections only

    Scenario: With the capture listener alone, the proxy opens no port
      Given the config has no proxy listener
      When the extension opens a captured tunnel to api.talon.one:443 for process 4242 at "/usr/bin/curl" and the app names api.talon.one in the handshake
      And the app sends its call
      Then the record says hotline.ingress capture and ID not-passed
      And the record says the program is process 4242 at "/usr/bin/curl"
      And nothing listens on the proxy port

  Rule: The extension's check that the proxy is there leaves no trace

    Scenario: A connection that sends nothing makes no record
      When a program opens the capture socket and closes it without sending anything
      Then no record is sent
