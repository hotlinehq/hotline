Feature: A stop or a reload in the middle of a call
  A stop or a config reload can come at any moment of a call. The fakes can
  hold a call at each step of its way to the vendor: the name lookup, the
  connection, the vendor's answer to the TLS handshake, the vendor's
  answer, half its body, and the end of its body. Each table puts the stop
  or the reload at every step (Peter, 2026-12-02,
  docs/decisions/held-steps.md).

  Scenario Outline: A stop lets a call at any step finish
    Given calls to the vendor hold at <step>
    When the app's call reaches the held step
    And the proxy starts stopping
    And the held step goes on
    Then the app gets the vendor's answer
    And the receiver got 1 call record

    Examples:
      | step    |
      | lookup  |
      | connect |
      | TLS     |
      | headers |
      | body    |
      | close   |

  Scenario Outline: A call at any step finishes on the config it started with
    Given calls to the vendor hold at <step>
    When the app's call reaches the held step
    And the config changes and the proxy reloads it
    And the held step goes on
    Then the app gets the vendor's answer
    And the app's next call gets the vendor's answer too
    And the held call was recorded under the old config, and the next call under the new one

    Examples:
      | step    |
      | lookup  |
      | connect |
      | TLS     |
      | headers |
      | body    |
      | close   |

  Scenario Outline: A call at any step is recorded when the proxy goes idle
    The idle config names no exporters, but the call's record still goes
    to those it started with (Peter, 2026-12-22).

    Given calls to the vendor hold at <step>
    When the app's call reaches the held step
    And the config loses its listeners and exporters and the proxy reloads it
    And the held step goes on
    Then the app gets the vendor's answer
    And the receiver got 1 call record

    Examples:
      | step    |
      | lookup  |
      | connect |
      | TLS     |
      | headers |
      | body    |
      | close   |

  Scenario: A replaced listener whose call outlasts the wait is named in a warning
    The old listener stops taking connections at once, but lets its calls
    finish only for a while: past that the proxy names it in a warning and
    lets it go, so a reload never waits forever. The call still ends well.

    Given a replaced listener has 100ms to finish its calls
    And calls to the vendor hold at headers
    When the app's call reaches the held step
    And the proxy listener moves to another port and the proxy reloads it
    Then the proxy logs a warning that listener proxy did not finish its calls in time
    And the held step goes on
    And the app gets the vendor's answer

  Scenario: A port a reload left closes at once, and a stop does not wait for the calls left on it
    A stop's time is also the time of what a reload replaced, so a call
    the old listener still holds ends when the stop's time does, and
    never keeps the proxy from stopping.

    Given a replaced listener has 60000ms to finish its calls
    And calls to the vendor hold at headers
    When the app's call reaches the held step
    And the proxy listener moves to another port and the proxy reloads it
    Then the old proxy port takes no more connections
    And the proxy stops, with 1 second to stop
    And the held step goes on
