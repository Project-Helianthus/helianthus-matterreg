"""Offline tests for the publication rule and the exclusion list.

Only a synthetic roster is used.
"""

from __future__ import annotations

import copy
import json
import re
import tempfile
import unittest
from pathlib import Path

from runtime.publication_rule import (
    EXCLUSIONS_PATH,
    KIND_RELATION,
    REASON_EXCLUDED,
    REASON_NO_DISPOSITION,
    REASON_RELATION,
    REASON_RESOURCE_ID,
    REASON_UNMAPPED,
    REASON_UNRECOGNISED,
    TRANSFORMED,
    UNKNOWN,
    UNSUPPORTED,
    WITHHELD as WITHHELD_DISPOSITION,
    ExclusionListError,
    PublicationRule,
    RosterRow,
    load_exclusions,
    parse_exclusions,
)


ROOT = Path(__file__).resolve().parents[1]
GO_RULE = ROOT / "publication" / "rule.go"

CURRENT = "synthetic.heat-pump-family.electrical-current"
POWER = "synthetic.heat-pump-family.electrical-power"
STATUS = "synthetic.heat-generator-family.operating-status"
EXCLUDED = "synthetic.ventilation-family.fan-speed"
SERVICE = "synthetic.heat-generator-family.service"
CONTAINS = "synthetic.heat-generator-family.contains"
BLANK = "synthetic.heat-generator-family.no-disposition"
HOSTS = "synthetic.heat-pump-family.hosts"
UNMAPPED = "synthetic.heat-pump-family.unmapped"

RES_A = "synthetic-resource-a"
RES_B = "synthetic-resource-b"
RES_C = "synthetic-resource-c"
RES_D = "synthetic-resource-d"

ROWS = (
    RosterRow(CURRENT, "fact", TRANSFORMED),
    RosterRow(POWER, "fact", TRANSFORMED),
    RosterRow(STATUS, "fact", UNKNOWN),
    RosterRow(EXCLUDED, "capability", TRANSFORMED),
    RosterRow(SERVICE, "service", UNSUPPORTED),
    RosterRow(CONTAINS, KIND_RELATION, WITHHELD_DISPOSITION),
    RosterRow(BLANK, "fact", ""),
    RosterRow(HOSTS, KIND_RELATION, TRANSFORMED),
)


class ExclusionListTest(unittest.TestCase):
    def test_committed_list_is_empty_and_shared_with_the_go_package(self) -> None:
        self.assertEqual(EXCLUSIONS_PATH, ROOT / "publication" / "exclusions.json")
        self.assertEqual(load_exclusions(), frozenset())
        self.assertEqual(json.loads(EXCLUSIONS_PATH.read_text(encoding="utf-8")), {"elements": []})
        source = GO_RULE.read_text(encoding="utf-8")
        self.assertIn("//go:embed exclusions.json\n", source)
        self.assertEqual(source.count("//go:embed"), 1)

    def test_rule_reads_the_committed_list_by_default(self) -> None:
        rule = PublicationRule(ROWS)
        self.assertIsNone(rule.withhold_reason(EXCLUDED, RES_A))

    def test_a_listed_element_is_excluded(self) -> None:
        with tempfile.TemporaryDirectory(dir=ROOT / ".tmp" if (ROOT / ".tmp").is_dir() else None) as directory:
            path = Path(directory) / "exclusions.json"
            path.write_text(json.dumps({"elements": [EXCLUDED]}), encoding="utf-8")
            rule = PublicationRule(ROWS, load_exclusions(path))
        self.assertEqual(rule.withhold_reason(EXCLUDED, RES_A), REASON_EXCLUDED)
        self.assertIsNone(rule.withhold_reason(CURRENT, RES_A))

    def test_malformed_list_is_refused(self) -> None:
        variants = {
            "not an object": b'["x"]',
            "no elements": b"{}",
            "null elements": b'{"elements":null}',
            "extra field": b'{"elements":[],"resources":[]}',
            "duplicate key": b'{"elements":[],"elements":[]}',
            "duplicate element": b'{"elements":["x","x"]}',
            "empty element": b'{"elements":[""]}',
            "padded element": b'{"elements":[" x"]}',
            "not text": b'{"elements":[1]}',
            "trailing data": b'{"elements":[]} {}',
            "empty document": b"",
            "invalid utf-8": b"\xff",
        }
        for name, data in variants.items():
            with self.subTest(name), self.assertRaises(ExclusionListError):
                parse_exclusions(data)


class PublicationRuleTest(unittest.TestCase):
    def setUp(self) -> None:
        self.rule = PublicationRule(ROWS, frozenset({EXCLUDED}))

    def test_every_disposition_has_its_named_reason(self) -> None:
        cases = {
            CURRENT: None,
            POWER: None,
            STATUS: "element disposition is unknown",
            SERVICE: "element disposition is unsupported",
            CONTAINS: "element disposition is withheld",
            BLANK: REASON_NO_DISPOSITION,
            HOSTS: REASON_RELATION,
            EXCLUDED: REASON_EXCLUDED,
            UNMAPPED: REASON_UNMAPPED,
            "": REASON_UNMAPPED,
        }
        for element, reason in cases.items():
            with self.subTest(element=element):
                self.assertEqual(self.rule.withhold_reason(element, RES_A), reason)

    def test_empty_or_malformed_resource_id_is_withheld(self) -> None:
        for resource_id in ("", " " + RES_A, RES_A + "\n", None):
            with self.subTest(resource_id=resource_id):
                self.assertEqual(self.rule.withhold_reason(CURRENT, resource_id), REASON_RESOURCE_ID)

    def test_every_row_field_decides(self) -> None:
        """Element: a rule keyed by anything else would publish the renamed row.
        Kind: a rule that ignores the kind would publish the relation.
        Disposition: a rule that treats any row as mapped would publish it."""
        rows = {
            "element": (RosterRow(CURRENT + ".other", "fact", TRANSFORMED), REASON_UNMAPPED),
            "kind": (RosterRow(CURRENT, KIND_RELATION, TRANSFORMED), REASON_RELATION),
            "disposition": (RosterRow(CURRENT, "fact", UNKNOWN), "element disposition is unknown"),
            "unrecognised disposition": (RosterRow(CURRENT, "fact", "proposed"), REASON_UNRECOGNISED),
        }
        for name, (row, reason) in rows.items():
            with self.subTest(field=name):
                self.assertEqual(PublicationRule((row,), frozenset()).withhold_reason(CURRENT, RES_A), reason)

    def test_ambiguous_roster_is_refused(self) -> None:
        cases = {
            "duplicate element": (RosterRow(CURRENT, "fact", TRANSFORMED), RosterRow(CURRENT, "fact", UNKNOWN)),
            "empty element": (RosterRow("", "fact", TRANSFORMED),),
            "padded element": (RosterRow(" " + CURRENT, "fact", TRANSFORMED),),
            "not a row": ((CURRENT, "fact", TRANSFORMED),),
        }
        for name, rows in cases.items():
            with self.subTest(name), self.assertRaises(ValueError):
                PublicationRule(rows, frozenset())

    def test_reasons_match_the_go_package(self) -> None:
        source = GO_RULE.read_text(encoding="utf-8")
        constants = dict(re.findall(r'^\t(Reason\w+)\s*=\s*"([^"]*)"$', source, re.MULTILINE))
        python = {
            "ReasonResourceID": REASON_RESOURCE_ID,
            "ReasonUnmapped": REASON_UNMAPPED,
            "ReasonExcluded": REASON_EXCLUDED,
            "ReasonRelation": REASON_RELATION,
            "ReasonNoDisposition": REASON_NO_DISPOSITION,
        }
        for name, reason in python.items():
            with self.subTest(name):
                self.assertEqual(constants.get(name), reason)
        self.assertIn(f'"{REASON_UNRECOGNISED}"', source)



if __name__ == "__main__":
    unittest.main()
