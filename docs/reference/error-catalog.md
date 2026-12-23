# cdx error catalog reference

<!-- Generated file. Do not edit by hand. See the note below. -->

**Who this is for / You will need.** Anyone who reads a Canton or Daml
ledger error and wants every entry of the error catalog built into
`cdx`, with all of its fields, on one page. You need nothing but a text
editor. Reading this page does not contact a ledger or a network.

This page is **generated** from the error catalog built into the `cdx`
binary (`internal/errcatalog/catalog.yaml`, read through
`errcatalog.Embedded()`). It is generated, so edits made here are overwritten. The
test `TestErrorCatalogReferenceNoDrift` in
`internal/docscheck/error_catalog_test.go` regenerates it in memory and
fails when the committed page differs. After a deliberate change to the
catalog, regenerate it with
`CDX_UPDATE_ERROR_REF=1 go test ./internal/docscheck -run TestErrorCatalogReferenceNoDrift`
and commit the result.

See [error-catalog.md](../error-catalog.md) for what the catalog is for,
the rules of its file and how `cdx explain` uses it.

## Entries

The catalog holds 10 entries.

| Code | cdx category | Canton category (id, gRPC status) | Summary |
|---|---|---|---|
| [`UNAUTHENTICATED`](#unauthenticated) | authorization | AuthInterceptorInvalidAuthenticationCredentials (6, UNAUTHENTICATED) | The request has no usable JWT on a participant that enforces JWT authentication. |
| [`PERMISSION_DENIED`](#permission_denied) | authorization | InsufficientPermission (7, PERMISSION_DENIED) | The token is valid but does not authorize this command or read. |
| [`DAML_AUTHORIZATION_ERROR`](#daml_authorization_error) | authorization | InvalidIndependentOfSystemState (8, INVALID_ARGUMENT) | The Daml model needs authority from parties that were not in actAs. |
| [`CONTRACT_NOT_FOUND`](#contract_not_found) | not_found | InvalidGivenCurrentSystemStateResourceMissing (11, NOT_FOUND) | A contract used by the command is unknown, not visible to the submitters, or already archived. |
| [`LOCAL_VERDICT_LOCKED_CONTRACTS`](#local_verdict_locked_contracts) | contention | ContentionOnSharedResources (2, ABORTED) | The transaction uses contracts that another transaction is still creating, reassigning or archiving. |
| [`CONTRACT_NOT_ACTIVE`](#contract_not_active) | interpretation | InvalidGivenCurrentSystemStateResourceMissing (11, NOT_FOUND) | The transaction fetches or exercises a contract it already consumed earlier in the same transaction. |
| [`TEMPLATE_PRECONDITION_VIOLATED`](#template_precondition_violated) | interpretation | InvalidIndependentOfSystemState (8, INVALID_ARGUMENT) | A create broke the ensure clause of the template. |
| [`UNHANDLED_EXCEPTION`](#unhandled_exception) | interpretation | InvalidGivenCurrentSystemStateOther (9, FAILED_PRECONDITION) | Daml code threw an exception, such as a failed assertion or abort, that nothing caught. |
| [`PACKAGE_SELECTION_FAILED`](#package_selection_failed) | environment | InvalidGivenCurrentSystemStateOther (9, FAILED_PRECONDITION) | No usable set of vetted package versions exists for the submitters and informees. |
| [`PACKAGE_NOT_FOUND`](#package_not_found) | environment | InvalidGivenCurrentSystemStateResourceMissing (11, NOT_FOUND) | The request names a package that is not on the ledger. |

## UNAUTHENTICATED

| Field | Value |
|---|---|
| Code | `UNAUTHENTICATED` |
| cdx category | `authorization` |
| Canton category | `AuthInterceptorInvalidAuthenticationCredentials` |
| Canton category id | 6 |
| gRPC status | `UNAUTHENTICATED` |
| Documentation | https://docs.canton.network/appdev/reference/error-codes |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/base/src/main/scala/com/digitalasset/canton/auth/AuthorizationChecksErrors.scala |
| Signals | `The command is missing a (valid) JWT token` |
| Corpus cases | - |

**Summary.** The request has no usable JWT on a participant that enforces JWT authentication.

**Cause.** The Ledger API request carried no bearer token, or the token could not be accepted as valid credentials, on a participant that requires authentication. Canton redacts the exact reason in the API response; the full reason is only in the participant log.

**Remediation.**

1. Send a valid JWT in the Authorization: Bearer header of every Ledger API request.
2. Check that the token has not expired and that it was issued by an identity provider the participant trusts.
3. Ask the participant operator for the reason in the participant log, matching the correlation id of the failed request.

## PERMISSION_DENIED

| Field | Value |
|---|---|
| Code | `PERMISSION_DENIED` |
| cdx category | `authorization` |
| Canton category | `InsufficientPermission` |
| Canton category id | 7 |
| gRPC status | `PERMISSION_DENIED` |
| Documentation | https://docs.canton.network/appdev/troubleshooting-guide/ledger-api-errors |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/base/src/main/scala/com/digitalasset/canton/auth/AuthorizationChecksErrors.scala |
| Signals | `The provided authorization token is not sufficient to authorize the intended command` |
| Corpus cases | - |

**Summary.** The token is valid but does not authorize this command or read.

**Cause.** The authenticated user lacks the rights the request needs, for example CanActAs for a submitting party or CanReadAs for a party whose data is read. Canton redacts the exact reason in the API response; the full reason is only in the participant log.

**Remediation.**

1. Check that the user has a CanActAs right for every party in actAs, and CanReadAs or CanActAs for every party it reads as.
2. Grant the missing right to the user through the participant user management, or use a token for a user that has it.
3. Ask the participant operator for the reason in the participant log, matching the correlation id of the failed request.

## DAML_AUTHORIZATION_ERROR

| Field | Value |
|---|---|
| Code | `DAML_AUTHORIZATION_ERROR` |
| cdx category | `authorization` |
| Canton category | `InvalidIndependentOfSystemState` |
| Canton category id | 8 |
| gRPC status | `INVALID_ARGUMENT` |
| Documentation | https://docs.canton.network/appdev/troubleshooting-guide/error-code-reference |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/CommandExecutionErrors.scala |
| Signals | `requires authorizers` |
| Corpus cases | - |

**Summary.** The Daml model needs authority from parties that were not in actAs.

**Cause.** Interpretation computed a different set of required authorizers than the parties that submitted the command. Typically a create needs the signatories of the new contract, or a choice needs its controllers, and one of those parties is missing from actAs.

**Remediation.**

1. Read the error text: it names the node, the authorizers the model requires and the parties that were given.
2. Add the missing parties to actAs, or change the model so the step does not need their authority, for example by using a propose and accept pattern.
3. Re-run the step with exactly the parties the model requires.

## CONTRACT_NOT_FOUND

| Field | Value |
|---|---|
| Code | `CONTRACT_NOT_FOUND` |
| cdx category | `not_found` |
| Canton category | `InvalidGivenCurrentSystemStateResourceMissing` |
| Canton category id | 11 |
| gRPC status | `NOT_FOUND` |
| Documentation | https://docs.canton.network/appdev/reference/error-codes |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/ConsistencyErrors.scala |
| Signals | `Contract could not be found with id` |
| Corpus cases | `c05-divulgence` |

**Summary.** A contract used by the command is unknown, not visible to the submitters, or already archived.

**Cause.** The Daml engine could not find a contract the command refers to. Either the participant does not know it, none of the submitting parties may see it (it was only divulged, never disclosed), or it was already archived. It also appears when another party archives the contract between your read and your use.

**Remediation.**

1. Check that the contract id is current: read the active contract set for the submitting party again before using it.
2. If the party only witnessed the contract through a nested fetch, pass the contract as a disclosed contract with its created event blob.
3. If another workflow may archive the contract, treat this as expected contention and re-read before retrying.

## LOCAL_VERDICT_LOCKED_CONTRACTS

| Field | Value |
|---|---|
| Code | `LOCAL_VERDICT_LOCKED_CONTRACTS` |
| cdx category | `contention` |
| Canton category | `ContentionOnSharedResources` |
| Canton category id | 2 |
| gRPC status | `ABORTED` |
| Documentation | https://docs.canton.network/appdev/reference/error-codes |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/base/src/main/scala/com/digitalasset/canton/protocol/LocalRejectError.scala |
| Signals | `Rejected transaction is referring to locked contracts` |
| Corpus cases | - |

**Summary.** The transaction uses contracts that another transaction is still creating, reassigning or archiving.

**Cause.** At least one input contract is locked by an in-flight transaction. If that transaction fails, the contract becomes usable again, so this transaction may succeed on a later attempt.

**Remediation.**

1. Retry the command after a short delay, with exponential backoff and a bounded number of attempts.
2. Reuse the same command id when retrying so command deduplication prevents a double submit.
3. If it happens constantly, redesign the workflow so concurrent commands do not compete for the same contract.

## CONTRACT_NOT_ACTIVE

| Field | Value |
|---|---|
| Code | `CONTRACT_NOT_ACTIVE` |
| cdx category | `interpretation` |
| Canton category | `InvalidGivenCurrentSystemStateResourceMissing` |
| Canton category id | 11 |
| gRPC status | `NOT_FOUND` |
| Documentation | https://docs.canton.network/appdev/troubleshooting-guide/error-code-reference |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/CommandExecutionErrors.scala |
| Signals | - |
| Corpus cases | - |

**Summary.** The transaction fetches or exercises a contract it already consumed earlier in the same transaction.

**Cause.** During interpretation, an exercise or fetch reached a contract that a previous node of the same transaction already archived. This is a flaw in how the command or choice body is composed, not a conflict with another user.

**Remediation.**

1. Look at the order of nodes in the transaction: do not use a contract after a consuming choice on it.
2. Use the contract id returned by the earlier choice, or a non-consuming choice, where the model needs the contract again.
3. Fix the choice body or the command list; a retry without a change fails the same way.

## TEMPLATE_PRECONDITION_VIOLATED

| Field | Value |
|---|---|
| Code | `TEMPLATE_PRECONDITION_VIOLATED` |
| cdx category | `interpretation` |
| Canton category | `InvalidIndependentOfSystemState` |
| Canton category id | 8 |
| gRPC status | `INVALID_ARGUMENT` |
| Documentation | https://docs.canton.network/appdev/troubleshooting-guide/error-code-reference |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/CommandExecutionErrors.scala |
| Signals | `Template precondition violated` |
| Corpus cases | - |

**Summary.** A create broke the ensure clause of the template.

**Cause.** The contract arguments of a create do not satisfy the ensure clause (precondition) of the template, so the contract cannot be created.

**Remediation.**

1. Read the template's ensure clause and compare it with the arguments of the create.
2. Correct the arguments in the command or scenario so the clause holds.
3. If the clause rejects a case the workflow should allow, change the template.

## UNHANDLED_EXCEPTION

| Field | Value |
|---|---|
| Code | `UNHANDLED_EXCEPTION` |
| cdx category | `interpretation` |
| Canton category | `InvalidGivenCurrentSystemStateOther` |
| Canton category id | 9 |
| gRPC status | `FAILED_PRECONDITION` |
| Documentation | https://docs.canton.network/appdev/troubleshooting-guide/error-code-reference |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/CommandExecutionErrors.scala |
| Signals | - |
| Corpus cases | - |

**Summary.** Daml code threw an exception, such as a failed assertion or abort, that nothing caught.

**Cause.** A choice body or a helper threw a Daml exception (for example from assert, abort or error) and no try-catch handled it, so the whole transaction was rejected.

**Remediation.**

1. Find the assert, abort or error call that fired; the error text names the exception.
2. Check whether the arguments or the state of the contracts violate an assumption the choice body makes.
3. Fix the arguments, or make the choice body handle the case explicitly.

## PACKAGE_SELECTION_FAILED

| Field | Value |
|---|---|
| Code | `PACKAGE_SELECTION_FAILED` |
| cdx category | `environment` |
| Canton category | `InvalidGivenCurrentSystemStateOther` |
| Canton category id | 9 |
| gRPC status | `FAILED_PRECONDITION` |
| Documentation | https://docs.canton.network/appdev/reference/error-codes |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/CommandExecutionErrors.scala |
| Signals | - |
| Corpus cases | - |

**Summary.** No usable set of vetted package versions exists for the submitters and informees.

**Cause.** Topology-aware package selection could not choose package versions that every submitting and informee participant has vetted, so the command cannot be prepared. The usual cause is a package or version that is not vetted on one of the participants involved.

**Remediation.**

1. Upload the DAR that holds the package to every participant involved and confirm that it is vetted there.
2. Check that the command's package name, or package id, matches a version that all of those participants have vetted.
3. Read the full error text for the package names involved.

## PACKAGE_NOT_FOUND

| Field | Value |
|---|---|
| Code | `PACKAGE_NOT_FOUND` |
| cdx category | `environment` |
| Canton category | `InvalidGivenCurrentSystemStateResourceMissing` |
| Canton category id | 11 |
| gRPC status | `NOT_FOUND` |
| Documentation | https://docs.canton.network/appdev/troubleshooting-guide/ledger-api-errors |
| Source | https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/RequestValidationErrors.scala |
| Signals | `Could not find package` |
| Corpus cases | - |

**Summary.** The request names a package that is not on the ledger.

**Cause.** A read or interpretation step refers to a package id that the participant does not have, because the DAR was never uploaded to this participant.

**Remediation.**

1. Build the project and upload its DAR to the participant, then confirm the package appears in the package list.
2. Check that the package id or package name in the request matches the DAR that was uploaded.
3. After the upload, retry the command.
