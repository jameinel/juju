// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"regexp"
)

// cause is a known reason for tests to fail on PostgreSQL.
type cause struct {
	// name identifies the cause in the report.
	name string
	// fix says what has to change for these tests to pass.
	fix string
	// patterns match a database error followed by the statement that failed.
	// If a test logged no unexpected database error, they match its output.
	// The first cause that matches is used.
	patterns []*regexp.Regexp
	// tests lists the tests to match by name, because neither a database
	// error nor their output identifies the cause. Each entry is a package
	// path inside the module, a space, and the test name.
	tests []string
}

func patterns(exprs ...string) []*regexp.Regexp {
	compiled := make([]*regexp.Regexp, len(exprs))
	for i, expr := range exprs {
		compiled[i] = regexp.MustCompile(expr)
	}
	return compiled
}

// knownCauses lists what still has to be fixed. Remove a cause, or a test
// from its list, together with the change that fixes it.
var knownCauses = []cause{{
	name: "unquoted-user",
	fix:  `quote the table name "user"; PostgreSQL reads it as the current role`,
	patterns: patterns(
		`syntax error at or near "user"`,
		`(?s)syntax error at or near "\.".*\buser\.`,
		`(?s)operator does not exist: text = uuid.*\bJOIN\s+user\s+AS\b`,
	),
	tests: []string{
		// SELECT COUNT(*) FROM user returns 1, not an error.
		"agent/agentbootstrap TestFreshStateSuite/TestPreparationDoesNotChangeConfigOrState",
	},
}, {
	name: "empty-in",
	fix:  "do not run the query with an empty list; only SQLite accepts IN ()",
	patterns: patterns(
		`(?s)syntax error at or near "\)".*\bIN \(\)`,
	),
}, {
	name: "ignored-constraint-error",
	fix:  "use ON CONFLICT DO NOTHING; PostgreSQL aborts the transaction when a statement fails",
	patterns: patterns(
		`current transaction is aborted`,
		`commit unexpectedly resulted in rollback`,
	),
}, {
	name: "sqlite-datetime",
	fix:  "use CURRENT_TIMESTAMP or pass the time as an argument, and use TIMESTAMP columns",
	patterns: patterns(
		`function datetime\(.*\) does not exist`,
		`type "datetime" does not exist`,
	),
}, {
	name:     "ifnull",
	fix:      "use COALESCE instead of IFNULL",
	patterns: patterns(`function ifnull\(.*\) does not exist`),
}, {
	name:     "insert-or",
	fix:      "use ON CONFLICT instead of INSERT OR IGNORE and INSERT OR REPLACE",
	patterns: patterns(`(?s)syntax error at or near "OR".*\bINSERT OR (IGNORE|REPLACE)\b`),
}, {
	name: "sqlite-string-function",
	fix:  "replace GROUP_CONCAT and INSTR",
	patterns: patterns(
		`function (group_concat|instr)\(.*\) does not exist`,
	),
}, {
	name:     "group-by",
	fix:      "group by every selected column, or aggregate it",
	patterns: patterns(`must appear in the GROUP BY clause or be used in an aggregate function`),
}, {
	name: "ambiguous-upsert-column",
	fix:  "qualify the column with its table name after DO UPDATE",
	patterns: patterns(
		`(?s)column reference ".*" is ambiguous.*\bDO UPDATE\b`,
	),
}, {
	name:     "upsert-without-target",
	fix:      "name the conflicting columns before DO UPDATE",
	patterns: patterns(`ON CONFLICT DO UPDATE requires inference specification`),
}, {
	name: "nullable-primary-key",
	fix:  "do not store NULL in a primary key column",
	patterns: patterns(
		`null value in column "application_endpoint_uuid" of relation "application_exposed_endpoint_(cidr|space)"`,
	),
}, {
	name: "integer-for-boolean",
	fix:  "use a boolean value for a boolean column, and an integer for an integer column",
	patterns: patterns(
		`is of type boolean but expression is of type integer`,
		`unable to encode [01] into binary format for bool`,
		`unable to encode (true|false) into binary format for int`,
	),
}, {
	name:     "integer-for-timestamp",
	fix:      "use a time for a timestamp column",
	patterns: patterns(`is of type timestamp with time zone but expression is of type integer`),
}, {
	name:     "string-for-integer",
	fix:      "do not compare an integer column with an empty string",
	patterns: patterns(`invalid input syntax for type bigint: ""`),
}, {
	name:     "blob-literal",
	fix:      "pass the bytes as an argument; X'...' is a bit string in PostgreSQL",
	patterns: patterns(`is of type bytea but expression is of type bit`),
}, {
	name:     "nul-in-text",
	fix:      "do not store a NUL byte in a TEXT column",
	patterns: patterns(`invalid byte sequence for encoding "UTF8": 0x00`),
}, {
	name:     "double-quoted-string",
	fix:      "use single quotes or an argument; double quotes name a column",
	patterns: patterns(`column "[0-9a-f]{8}-[0-9a-f-]{27}" does not exist`),
}, {
	name:     "untyped-argument",
	fix:      "build the string in Go, or cast the argument of CONCAT to TEXT",
	patterns: patterns(`(?s)could not determine data type of parameter.*\bCONCAT\(`),
}, {
	name: "sqlite-catalog",
	fix:  "replace PRAGMA, sqlite_schema and rowid",
	patterns: patterns(
		`syntax error at or near "PRAGMA"`,
		`function pragma_\w+\(.*\) does not exist`,
		`relation "sqlite_(schema|master)" does not exist`,
		`column "rowid" does not exist`,
	),
}, {
	name: "sqlite-trigger",
	fix:  "create and drop triggers through a helper that supports both databases",
	patterns: patterns(
		`(?s)syntax error at or near "\w+".*\bCREATE TRIGGER\b`,
		`(?s)syntax error at or near ";".*\bDROP TRIGGER\b`,
	),
}, {
	name: "sqlite-error-text",
	fix:  "check the kind of error, not the text of the SQLite message",
	patterns: patterns(
		`(CHECK|FOREIGN KEY|NOT NULL|UNIQUE) constraint failed`,
		`ERROR: model table is immutable, only insertions are allowed`,
	),
}, {
	name: "row-order",
	fix:  "sort the rows, and choose where NULL goes",
	tests: []string{
		"domain/application/state TestApplicationEndpointStateSuite/TestInsertApplicationEndpointBindOneToBeta",
		"domain/application/state TestApplicationEndpointStateSuite/TestInsertApplicationEndpointBindOneToBetaDefaultedGamma",
		"domain/resource/state TestResourceSuite/TestListResources",
	},
}, {
	name: "time-range",
	fix:  "use a time that PostgreSQL can store",
	tests: []string{
		"domain/macaroon/state TestRootKeyStateSuite/TestFindLatestKeyCreatedAfter",
	},
}, {
	name: "time-precision",
	fix:  "use a time in whole microseconds, the precision that PostgreSQL stores",
	tests: []string{
		"domain/application/state TestApplicationStateSuite/TestCreateApplicationWithStatus",
		"domain/application/state TestUnitStateSuite/TestUpdateCAASUnitStatuses",
		"domain/operation/state TestMigrationSuite/TestImportOperationsWithSingleUnitTask",
		"domain/relation/state TestRelationSuite/TestGetGoalStateRelationDataForApplication",
		"domain/removal/state/model TestApplicationSuite/TestApplicationRemovalNotExistsSuccess",
		"domain/removal/state/model TestCharmSuite/TestCharmScheduleRemoval",
		"domain/removal/state/model TestMachineSuite/TestMachineRemovalNotExistsSuccess",
		"domain/removal/state/model TestModelSuite/TestControllerModelRemovalNormalSuccess",
		"domain/removal/state/model TestModelSuite/TestControllerModelRemovalNotExistsSuccess",
		"domain/removal/state/model TestModelSuite/TestModelRemovalNormalSuccess",
		"domain/removal/state/model TestModelSuite/TestModelRemovalNotExistsSuccess",
		"domain/removal/state/model TestRelationSuite/TestRelationRemovalNormalSuccess",
		"domain/removal/state/model TestRelationSuite/TestRelationRemovalNotExistsSuccess",
		"domain/removal/state/model TestRelationWithRemoteConsumerSuite/TestRelationWithRemoteConsumerScheduleRemovalNormalSuccess",
		"domain/removal/state/model TestRelationWithRemoteConsumerSuite/TestRelationWithRemoteConsumerScheduleRemovalNotExistsSuccess",
		"domain/removal/state/model TestRelationWithRemoteOffererSuite/TestRelationWithRemoteOffererScheduleRemovalNotExistsSuccess",
		"domain/removal/state/model TestRemoteApplicationOffererSuite/TestRemoteApplicationOffererScheduleRemovalNormalSuccess",
		"domain/removal/state/model TestRemoteApplicationOffererSuite/TestRemoteApplicationOffererScheduleRemovalNotExistsSuccess",
		"domain/removal/state/model TestStorageSuite/TestFilesystemScheduleRemovalSuccess",
		"domain/removal/state/model TestStorageSuite/TestScheduleStorageAttachmentRemovalSuccess",
		"domain/removal/state/model TestStorageSuite/TestStorageInstanceScheduleRemoval",
		"domain/removal/state/model TestStorageSuite/TestVolumeScheduleRemovalSuccess",
		"domain/removal/state/model TestUnitSuite/TestUndeployedUnitScheduleRemoval",
		"domain/removal/state/model TestUnitSuite/TestUndeployedUnitScheduleRemovalRoundTrip",
		"domain/removal/state/model TestUnitSuite/TestUnitRemovalNotExistsSuccess",
		"domain/secret/state TestStateSuite/TestSecretRotated",
		"domain/secretbackend/state TestStateSuite/TestCreateSecretBackend",
		"domain/secretbackend/state TestStateSuite/TestGetSecretBackendRotateChanges",
		"domain/secretbackend/state TestStateSuite/TestSecretBackendRotated",
		"domain/secretbackend/state TestStateSuite/TestUpdateSecretBackend",
		"domain/secretbackend/state TestStateSuite/TestUpdateSecretBackendWithNoRotateNoConfig",
		"domain/status/state/model TestCrossModelRelationSuite/TestGetRemoteApplicationOffererStatuses",
		"domain/status/state/model TestCrossModelRelationSuite/TestSetRemoteApplicationOffererStatus",
		"domain/status/state/model TestCrossModelRelationSuite/TestSetRemoteApplicationOffererStatusByApplicationUUID",
		"domain/status/state/model TestCrossModelRelationSuite/TestSetRemoteApplicationOffererStatusMultipleTimes",
		"domain/status/state/model TestModelStateSuite/TestGetApplicationAndUnitStatusesK8sServiceAddress",
		"domain/status/state/model TestModelStateSuite/TestGetApplicationAndUnitStatusesWithMultipleRelations",
		"domain/status/state/model TestModelStateSuite/TestGetApplicationAndUnitStatusesWithRelations",
		"domain/status/state/model TestModelStateSuite/TestGetApplicationAndUnitStatusesWorkloadVersion",
		"domain/status/state/model TestModelStateSuite/TestGetMachineAgentStatusPresentViaChildMachine",
		"domain/status/state/model TestModelStateSuite/TestSetApplicationStatus",
		"domain/status/state/model TestModelStateSuite/TestSetApplicationStatusMultipleTimes",
		"domain/status/state/model TestModelStateSuite/TestSetApplicationStatusWithNoData",
		"domain/status/state/model TestModelStateSuite/TestSetMachineStatusSuccess",
		"domain/status/state/model TestModelStateSuite/TestSetMachineStatusSuccessWithData",
		"domain/status/state/model TestModelStateSuite/TestSetOperatorStatus",
		"domain/status/state/model TestModelStateSuite/TestSetOperatorStatusMultipleTimes",
		"domain/status/state/model TestModelStateSuite/TestSetOperatorStatusWithNoData",
		"domain/status/state/model TestStorageSuite/TestImportFilesystemStatus",
		"domain/status/state/model TestStorageSuite/TestImportVolumeStatus",
		"domain/status/state/model TestStorageSuite/TestSetFilesystemStatus",
		"domain/status/state/model TestStorageSuite/TestSetFilesystemStatusInitialMissing",
		"domain/status/state/model TestStorageSuite/TestSetFilesystemStatusMultipleTimes",
		"domain/status/state/model TestStorageSuite/TestSetVolumeStatus",
		"domain/status/state/model TestStorageSuite/TestSetVolumeStatusInitialMissing",
		"domain/status/state/model TestStorageSuite/TestSetVolumeStatusMultipleTimes",
		"domain/storage/state TestStorageSuite/TestCreateStorageInstanceWithExistingFilesystem",
		"domain/storage/state TestStorageSuite/TestCreateStorageInstanceWithExistingVolumeBackedFilesystem",
	},
}}
