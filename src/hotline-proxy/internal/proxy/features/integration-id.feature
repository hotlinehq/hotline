Feature: Reading the integration ID
  The integration ID is the user name in "Proxy-Authorization: Basic".
  The password is ignored for now.

  Background:
    Given integration talon-shop-a with an api for host api.talon.one

  Scenario: The ID picks the integration and its api
    When an app calls https://api.talon.one with "Proxy-Authorization: Basic" for "talon-shop-a:x"
    Then the integration ID is talon-shop-a
    And the api for api.talon.one is used, with its spec, TLS origination setting and vendorTimeout

  Scenario Outline: Accepted forms of the header
    When an app calls https://api.talon.one with "Proxy-Authorization: <scheme>" for "<credentials>"
    Then the integration ID is talon-shop-a

    Examples:
      | scheme | credentials    |
      | Basic  | talon-shop-a:x |
      | Basic  | talon-shop-a:  |
      | basic  | talon-shop-a:x |
      | BASIC  | talon-shop-a:x |

  Scenario: No ID sent
    When an app calls https://api.talon.one without Proxy-Authorization
    Then the not-passed settings apply
    And there is no integration ID

  Scenario: Unknown ID
    The record has the ID and says that it is not known (Peter, 2026-12-24).
    The numbers and the ledger's chains do not have it: an app could
    otherwise make up IDs without end, each a new series (Peter, 2026-11-17).
    When an app calls https://api.talon.one with the ID "talon-shop-x"
    Then the not-passed settings apply
    And the integration ID is talon-shop-x, not known
    And the vendor's certificate record says not_known and has no ID, as other calls point to it too

  Scenario: An unknown ID that is very long is cut
    Every record of a tunnel has the ID that was sent once, so a long one
    would make many large records, and a collector refuses them with those of
    other integrations in the same batch.
    When an app calls https://api.talon.one with an ID of 300 letters
    Then the record has the first 252 letters and "…", not known

  Scenario: Host outside the integration's apis
    When an app calls https://api.stripe.com with the ID "talon-shop-a"
    Then the not-passed settings apply
    And the integration ID is talon-shop-a

  Scenario Outline: Broken headers count as no ID
    When an app calls https://api.talon.one with <header>
    Then the not-passed settings apply
    And there is no integration ID

    Examples:
      | header                                         |
      | "Proxy-Authorization: Bearer abc"              |
      | "Proxy-Authorization: Basic !!not-base64!!"    |
      | Basic credentials with no colon                |
      | Basic credentials with an empty user name      |
      | two Proxy-Authorization headers                |

  Scenario: The header never leaks
    When an app calls with a broken Proxy-Authorization header
    Then its value appears in no log, error or record
