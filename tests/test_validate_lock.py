"""The module pin of the lock: each identity and target field is checked alone."""

from __future__ import annotations

import copy
import hashlib
import json
from pathlib import Path
import sys
import tempfile
import types
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "tools"))
import validate_lock as pin_checker  # noqa: E402
from validate_lock import validate_module_pin  # noqa: E402

CHECKOUT_KEYS = ("repository", "commit", "upstream_merge", "data_model", "blobs")
SYNTHETIC_MAPPING = {
    "repository": "https://example.invalid/synthetic-docs-semantic.git",
    "path": "synthetic/matter-1.6.1-roster.json",
    "sha256": hashlib.sha256(b"synthetic docs-semantic roster").hexdigest(),
}


def direct_requirement(root: Path = ROOT) -> tuple[str, str]:
    """Read the single direct module requirement. A block entry is not that pin."""
    found = [
        (parts[1], parts[2])
        for line in (root / "go.mod").read_text(encoding="utf-8").splitlines()
        if (parts := line.split()) and len(parts) == 3 and parts[0] == "require"
    ]
    if len(found) != 1:
        raise AssertionError("direct module requirement must be exactly one require line")
    return found[0]


def sum_checksum(module: str, tag: str, *, go_mod: bool, root: Path = ROOT) -> str:
    """Return the one zip or go.mod h1 recorded for the module requirement."""
    version = f"{tag}/go.mod" if go_mod else tag
    values: list[str] = []
    for line in (root / "go.sum").read_text(encoding="utf-8").splitlines():
        parts = line.split()
        if len(parts) == 3 and parts[0] == module and parts[1] == version and parts[2].startswith("h1:"):
            values.append(parts[2])
    if len(values) != 1:
        raise AssertionError("module sum must record exactly one matching checksum")
    return values[0]


def shifted_tag(tag: str) -> str:
    """Return the same module line with only the last numeric component changed."""
    numbers = [int(part) for part in tag.removeprefix("v").split(".")]
    numbers[-1] += 1
    return "v" + ".".join(str(number) for number in numbers)


def with_value(document: dict, path: tuple[str, ...], value: object) -> dict:
    changed = copy.deepcopy(document)
    cursor = changed
    for key in path[:-1]:
        cursor = cursor[key]
    cursor[path[-1]] = value
    return changed


class ModulePinTest(unittest.TestCase):
    """Each identity field is rejected alone, and each listed mutation lets that field through."""

    def setUp(self) -> None:
        self.lock = json.loads((ROOT / "sdk" / "matter-sdk.lock.json").read_text(encoding="utf-8"))
        self.module, self.tag = direct_requirement()
        self.assertEqual(validate_module_pin(self.lock, ROOT), [])

    def test_lock_names_module_path_tag_and_zip_checksum(self) -> None:
        """The lock pin is the module path, tag and zip checksum, with no checkout identity.

        Fields varied, and the production comparison a wrong value must fail:
        provider — equality with the provider name skipped.
        module — case-insensitive or prefix comparison.
        release_tag — major.minor comparison, or a range.
        checksum — zip checksum skipped, or the go.mod checksum accepted in its place.
        model name and model version — model omitted from the comparison.
        checkout keys — a repository or commit key treated as part of the pin.
        """
        lock_text = (ROOT / "sdk" / "matter-sdk.lock.json").read_text(encoding="utf-8")
        sdk = json.loads(lock_text)["sdk"]
        module, tag = direct_requirement()
        self.assertEqual(sdk.get("provider"), "go-fabric")
        self.assertEqual(sdk.get("module"), module)
        self.assertEqual(sdk.get("module"), "thingfabric.dev/go-fabric")
        self.assertFalse(str(sdk.get("module", "")).startswith(module + "/"))
        self.assertEqual(sdk.get("release_tag"), tag)
        self.assertNotEqual(sdk.get("release_tag"), ".".join(tag.removeprefix("v").split(".")[:2]))
        self.assertEqual(sdk.get("checksum"), sum_checksum(module, tag, go_mod=False))
        self.assertNotEqual(sdk.get("checksum"), sum_checksum(module, tag, go_mod=True))
        self.assertEqual(sdk.get("model"), {"name": "Matter", "version": "1.6.1"})
        self.assertNotIn("connectedhomeip", lock_text)
        for key in CHECKOUT_KEYS:
            self.assertNotIn(key, sdk)

    def test_each_identity_and_target_field_is_required(self) -> None:
        """Vary provider, module, release_tag, checksum, model name, model version and each target field."""
        samples = {
            "provider": with_value(self.lock, ("sdk", "provider"), "other-provider"),
            "module case": with_value(self.lock, ("sdk", "module"), "Thingfabric.dev/go-fabric"),
            "module prefix": with_value(self.lock, ("sdk", "module"), self.module + "/extra"),
            "release_tag patch": with_value(self.lock, ("sdk", "release_tag"), shifted_tag(self.tag)),
            "release_tag range": with_value(self.lock, ("sdk", "release_tag"), ">=" + self.tag),
            "zip checksum": with_value(self.lock, ("sdk", "checksum"), sum_checksum(self.module, self.tag, go_mod=True)),
            "model name": with_value(self.lock, ("sdk", "model", "name"), "Other"),
            "model version": with_value(self.lock, ("sdk", "model", "version"), "1.7"),
            "mapping": with_value(self.lock, ("mapping",), {"path": "synthetic"}),
            "checkout key": with_value(self.lock, ("sdk", "commit"), "synthetic"),
        }
        for name, section, field, value in (
            ("device name", "device_type", "name", "Other Sensor"),
            ("device id", "device_type", "id", "0x0511"),
            ("device revision", "device_type", "revision", 2),
            ("topology name", "power_topology_cluster", "name", "Other Topology"),
            ("topology id", "power_topology_cluster", "id", "0x009D"),
            ("topology revision", "power_topology_cluster", "revision", 2),
            ("measurement name", "electrical_power_measurement_cluster", "name", "Other Measurement"),
            ("measurement id", "electrical_power_measurement_cluster", "id", "0x0091"),
            ("measurement revision", "electrical_power_measurement_cluster", "revision", 4),
            ("current name", "active_current_attribute", "name", "OtherCurrent"),
            ("current id", "active_current_attribute", "id", "0x0006"),
            ("current optional", "active_current_attribute", "optional", False),
        ):
            samples[name] = with_value(self.lock, ("target", section, field), value)
        for name, sample in samples.items():
            with self.subTest(field=name):
                self.assertTrue(validate_module_pin(sample, ROOT), name)

    def test_absent_or_replaced_checksum_mutation_is_killed(self) -> None:
        """checksum — comparison skipped when the zip line is absent, or the go.mod line used in its place."""
        source = Path(pin_checker.__file__).read_text(encoding="utf-8")
        mutations = {
            "absent zip line": (
                'if checksum is None:\n        reasons.append("module zip checksum is absent")',
                "if checksum is None:\n        return []",
            ),
            "go.mod checksum": (
                "recorded_checksum(sums, module, tag)",
                'recorded_checksum(sums, module, f"{tag}/go.mod")',
            ),
        }
        for name, (old, new) in mutations.items():
            with self.subTest(mutant=name), tempfile.TemporaryDirectory() as directory:
                self.assertEqual(source.count(old), 1)
                checker = load_checker(source.replace(old, new))
                if name == "go.mod checksum":
                    with self.assertRaises(AssertionError):
                        self.assertEqual(checker(self.lock, ROOT), [])
                    continue
                root = directory_without_zip(Path(directory), self.module, self.tag)
                with self.assertRaises(AssertionError):
                    self.assertTrue(checker(self.lock, root))

    def test_accepted_roster_and_profile_pins_are_accepted_by_shape(self) -> None:
        digest = hashlib.sha256(b"synthetic profile").hexdigest()
        self.assertEqual(validate_module_pin(with_value(self.lock, ("mapping",), SYNTHETIC_MAPPING), ROOT), [])
        self.assertEqual(validate_module_pin(with_value(self.lock, ("accepted_runtime_composition_profile_sha256",), digest), ROOT), [])
        for name, mapping in (
            ("extra key", {**SYNTHETIC_MAPPING, "commit": "synthetic"}),
            ("missing key", {"repository": SYNTHETIC_MAPPING["repository"], "path": SYNTHETIC_MAPPING["path"]}),
            ("digest not hex", {**SYNTHETIC_MAPPING, "sha256": "synthetic"}),
        ):
            with self.subTest(mapping=name):
                self.assertTrue(validate_module_pin(with_value(self.lock, ("mapping",), mapping), ROOT))
        self.assertTrue(validate_module_pin(with_value(self.lock, ("accepted_runtime_composition_profile_sha256",), "synthetic"), ROOT))

    def test_identity_comparison_mutants_are_killed(self) -> None:
        """provider, module, release_tag, model, mapping shape, checksum, checkout key and target identity."""
        source = Path(pin_checker.__file__).read_text(encoding="utf-8")
        mutations = {
            "skip provider": ('sdk["provider"] != "go-fabric"', "False"),
            "casefold module": ("sdk[\"module\"] != module", "sdk[\"module\"].casefold() != module.casefold()"),
            "prefix module": ("sdk[\"module\"] != module", "not sdk[\"module\"].startswith(module)"),
            "major minor tag": (
                'sdk["release_tag"] != tag',
                'sdk["release_tag"].split(".")[:2] != tag.split(".")[:2]',
            ),
            "skip model": ('sdk["model"] != {"name": "Matter", "version": "1.6.1"}', "False"),
            "allow extra sdk keys": ("set(lock[\"sdk\"]) != SDK_FIELDS", "not SDK_FIELDS <= set(lock[\"sdk\"])"),
            "skip mapping shape": ("(not isinstance(mapping, dict) or set(mapping) != MAPPING_FIELDS)", "False"),
            "skip checksum identity": ('sdk["checksum"] != checksum', "False"),
            "revision only target": (
                "if target.get(key) != expected:",
                "if isinstance(expected, dict) and expected.get(\"revision\") is not None and "
                "target.get(key, {}).get(\"revision\") != expected.get(\"revision\"):",
            ),
        }
        samples = {
            "skip provider": with_value(self.lock, ("sdk", "provider"), "other-provider"),
            "casefold module": with_value(self.lock, ("sdk", "module"), "Thingfabric.dev/go-fabric"),
            "prefix module": with_value(self.lock, ("sdk", "module"), self.module + "/extra"),
            "major minor tag": with_value(self.lock, ("sdk", "release_tag"), shifted_tag(self.tag)),
            "skip model": with_value(self.lock, ("sdk", "model", "version"), "1.7"),
            "allow extra sdk keys": with_value(self.lock, ("sdk", "commit"), "synthetic"),
            "skip mapping shape": with_value(self.lock, ("mapping",), {**SYNTHETIC_MAPPING, "commit": "synthetic"}),
            "skip checksum identity": with_value(self.lock, ("sdk", "checksum"), sum_checksum(self.module, self.tag, go_mod=True)),
            "revision only target": with_value(self.lock, ("target", "device_type", "name"), "Other Sensor"),
        }
        for name, (old, new) in mutations.items():
            with self.subTest(mutant=name):
                self.assertEqual(source.count(old), 1)
                checker = load_checker(source.replace(old, new))
                with self.assertRaises(AssertionError):
                    self.assertTrue(checker(samples[name], ROOT))


def load_checker(source: str):
    module = types.ModuleType("tools._pin_mutant")
    module.__dict__["__file__"] = pin_checker.__file__
    exec(compile(source, pin_checker.__file__, "exec"), module.__dict__)
    return module.validate_module_pin


def directory_without_zip(root: Path, module: str, tag: str) -> Path:
    (root / "go.mod").write_text((ROOT / "go.mod").read_text(encoding="utf-8"), encoding="utf-8")
    kept = [
        line
        for line in (ROOT / "go.sum").read_text(encoding="utf-8").splitlines()
        if line.split()[:2] != [module, tag]
    ]
    (root / "go.sum").write_text("\n".join(kept) + "\n", encoding="utf-8")
    return root


if __name__ == "__main__":
    unittest.main()
