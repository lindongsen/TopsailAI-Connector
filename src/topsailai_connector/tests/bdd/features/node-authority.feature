Feature: The Node controls every permission
  The Node is the only authority for permissions. A scope names an area and a
  permission names an action, and both are decided by the Node's own policy file.
  Nothing outside the Node can widen either one.

  Scenario: A granted read succeeds
    Given a policy that grants read on scope "project"
    And a file "note.txt" inside the scope containing "hello"
    When the node loads the policy
    Then the node starts
    When the caller reads "note.txt" on scope "project"
    Then the caller receives "hello"

  Scenario: A scope with no grant refuses a read
    Given a policy that grants nothing on scope "project"
    And a file "note.txt" inside the scope containing "hello"
    When the node loads the policy
    Then the node starts
    When the caller reads "note.txt" on scope "project"
    Then the caller receives the code "denied"

  Scenario: An undefined scope refuses a read
    Given a policy that grants read on scope "project"
    And a file "note.txt" inside the scope containing "hello"
    When the node loads the policy
    Then the node starts
    When the caller reads "note.txt" on scope "other"
    Then the caller receives the code "denied"

  Scenario: A read grant does not imply a list grant
    Given a policy that grants read on scope "project"
    And a file "note.txt" inside the scope containing "hello"
    When the node loads the policy
    Then the node starts
    When the caller lists "." on scope "project"
    Then the caller receives the code "denied"

  Scenario: A read grant does not imply a stat grant
    Given a policy that grants read on scope "project"
    And a file "note.txt" inside the scope containing "hello"
    When the node loads the policy
    Then the node starts
    When the caller stats "note.txt" on scope "project"
    Then the caller receives the code "denied"

  Scenario: A granted write succeeds
    Given a policy that grants write on scope "project"
    When the node loads the policy
    Then the node starts
    When the caller writes "note.txt" on scope "project" with "hello"
    Then the write succeeded
    And the file "note.txt" inside the scope contains "hello"

  Scenario: A scope with no write grant refuses a write
    Given a policy that grants read on scope "project"
    When the node loads the policy
    Then the node starts
    When the caller writes "note.txt" on scope "project" with "hello"
    Then the caller receives the code "denied"
