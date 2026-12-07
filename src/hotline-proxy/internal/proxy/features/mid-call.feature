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
