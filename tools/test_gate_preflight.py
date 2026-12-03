#!/usr/bin/env python3
"""Self-check of preflight v2's units, ordering, list fallback and fixture environment. Fakes only: no PostgreSQL."""
import hashlib
import os
import shutil
import stat
import tempfile
import threading
import unittest
import zipfile
from pathlib import Path
from unittest import mock

import sys
sys.path.insert(0, str(Path(__file__).resolve().parent))
import gate_pool  # noqa: E402
import gate_preflight  # noqa: E402
import strict_gate  # noqa: E402


class UnitTests(unittest.TestCase):
    def test_sharded_units_cover_the_test_list_exactly_once(self):
        names = [f'TestExample{index:03d}' for index in range(50)]
        parallel = dict(gate_pool.EMPTY_PARALLEL, shards={'internal/fake': 6})
        units = gate_preflight.build_preflight_units(['./internal/fake'], parallel, lambda package: names)
        covered = [test for unit in units for test in (unit['tests'] or ())]
        self.assertEqual(sorted(covered), sorted(names))
        self.assertEqual(len(covered), len(set(covered)))
        self.assertTrue(all(unit['run'] for unit in units))

    def test_serial_tests_and_serial_packages_run_after_the_pool(self):
        parallel = dict(gate_pool.EMPTY_PARALLEL, serial=['internal/slow'],
                        serial_tests=['internal/fake.TestSerial'])
        units = gate_preflight.build_preflight_units(
            ['./internal/fake', './internal/slow'], parallel,
            lambda package: ['TestAlpha', 'TestSerial'] if package.endswith('fake') else ['TestSlow'])
        order, lock = [], threading.Lock()

        def record(unit):
            with lock:
                order.append(unit['unit'])

        gate_preflight.run_units(units, jobs=4, action=record, serial_packages=parallel['serial'])
        late = {unit['unit'] for unit in units if unit['serial'] or unit['package'] == './internal/slow'}
        first_late = min(order.index(name) for name in late)
        self.assertTrue(all(order.index(name) < first_late for name in order if name not in late), order)


class ListFallbackTests(unittest.TestCase):
    def test_lists_come_from_the_tree_when_present_else_from_this_tool(self):
        with tempfile.TemporaryDirectory() as directory:
            tree = Path(directory)
            lists = tree / 'tools/strict_gate'
            lists.mkdir(parents=True)
            (lists / 'known_debt.json').write_text('{"entries": []}')
            paths = gate_preflight.list_paths(tree)
            self.assertEqual(paths['known_debt.json'], lists / 'known_debt.json')
            self.assertEqual(paths['skip_allowlist.json'], gate_preflight.TOOL_LISTS / 'skip_allowlist.json')
            self.assertEqual(paths['parallel.json'], gate_preflight.TOOL_LISTS / 'parallel.json')
            notes = '\n'.join(gate_preflight.list_notes(paths))
            self.assertIn(str(lists / 'known_debt.json'), notes)
            self.assertIn(str(gate_preflight.TOOL_LISTS / 'parallel.json'), notes)


class UnitEnvironmentTests(unittest.TestCase):
    def test_unit_environment_carries_the_suite_fixture_paths(self):
        with tempfile.TemporaryDirectory() as directory:
            tree, scratch = Path(directory) / 'tree', Path(directory) / 'scratch'
            tree.mkdir()
            scratch.mkdir()
            environment = gate_preflight.unit_environment({}, tree, scratch, {'unit': 'unit_a'}, {})
            generated = tree / 'internal/content/builtin/generated'
            self.assertEqual(environment['GXB_BOOK_COMPILER_PAYLOAD'], str(generated / 'book_input_catalog.json'))
            self.assertEqual(environment['GXB_I9_10A_SCRATCH_JSON'], str(generated / 'workshop_input_catalog.json'))
            self.assertEqual(environment['GXB_SOCIAL_CATALOG_PATH'], str(generated / 'social_input_catalog.json'))

    def test_binaries_left_by_an_earlier_run_are_rebuilt(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            tools = root / 'bin'
            tools.mkdir()
            fake_go = tools / 'go'
            fake_go.write_text('#!/bin/sh\nwhile [ "$1" != "-o" ]; do shift; done\necho fresh > "$2"\n')
            fake_go.chmod(0o755)
            stale = root / 'scratch/binaries/gxb-api'
            stale.parent.mkdir(parents=True)
            stale.write_text('stale\n')
            path = os.environ['PATH']
            os.environ['PATH'] = f'{tools}:{path}'
            try:
                with mock.patch.object(gate_preflight.strict_gate, 'stock_fixtures', return_value={}):
                    environment = gate_preflight.base_environment({'binary': ['GXB_API_BINARY']}, root, root / 'scratch')
            finally:
                os.environ['PATH'] = path
            self.assertEqual(environment['GXB_API_BINARY'], str(stale))
            self.assertEqual(stale.read_text(), 'fresh\n')


class SelectionTests(unittest.TestCase):
    """ACCEPTANCE_V2_DESIGN section 3 on a synthetic `go list -deps -test -json` output."""
    module = 'example.local/backend'

    def record(self, path, deps=(), **extra):
        directory = path.split(' ')[0].removesuffix('.test').removesuffix('_test').removeprefix(self.module + '/')
        return {'ImportPath': path, 'Dir': f'/tree/{directory}', 'Deps': [self.module + '/' + dep for dep in deps], **extra}

    def graph(self):
        records = [
            {'ImportPath': 'fmt', 'Dir': '/goroot/fmt', 'Standard': True},
            self.record(f'{self.module}/internal/core', Module={'Path': self.module, 'Main': True}),
            self.record(f'{self.module}/internal/app', ['internal/core']),
            self.record(f'{self.module}/internal/integration/flow'),
            # The integration test imports app only from its external test package: the test binary carries the edge.
            self.record(f'{self.module}/internal/integration/flow_test [{self.module}/internal/integration/flow.test]',
                        ['internal/app', 'internal/core'], ForTest=f'{self.module}/internal/integration/flow'),
            self.record(f'{self.module}/internal/integration/flow.test', ['internal/integration/flow_test', 'internal/app', 'internal/core']),
            self.record(f'{self.module}/internal/lonely'),
        ]
        return gate_preflight.package_graph(records, Path('/tree'))

    def test_importers_through_test_imports_are_selected_with_reasons(self):
        selected = gate_preflight.impacted_packages(['internal/core/data/table.json'], self.graph())
        self.assertEqual(selected, {'./internal/core': 'changed', './internal/app': 'imports internal/core',
                                    './internal/integration/flow': 'imports internal/core'})

    def test_files_outside_internal_and_cmd_select_nothing(self):
        self.assertEqual(gate_preflight.impacted_packages(['docs/x.md', 'tools/strict_gate.py'], self.graph()), {})

    def test_triggers_name_their_gate(self):
        found = gate_preflight.triggers(['migrations/00158_x.sql', 'tools/strict_gate.py', 'cmd/gxb-api/main.go', 'internal/app/a.go'])
        self.assertEqual([line.split(':')[0] for line in found], ['trigger T1 schema', 'trigger T3 gate or toolchain', 'trigger T4 composition'])



def write_test_source(root, files):
    for name, text in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
    return root


class EnvironmentDiscoveryTests(unittest.TestCase):
    """A named string constant passed to os.Getenv/os.LookupEnv is a read of its literal value (I85_STRICT_GATE_V1)."""

    def source(self, files):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        return write_test_source(Path(directory.name), files)

    def test_a_named_constant_argument_is_a_read(self):
        root = self.source({'internal/flow/native_test.go': '''package flow_test

import "os"

const dsnVariable = "GXB_FLOW_DSN"

func dsn() string {
	return os.Getenv(dsnVariable)
}
'''})
        self.assertEqual(gate_pool.test_environment_reads(root),
                         {'GXB_FLOW_DSN': frozenset({'internal/flow/native_test.go'})})

    def test_literal_calls_are_still_reads(self):
        root = self.source({'internal/flow/native_test.go': '''package flow_test

import "os"

func first() string {
	return os.Getenv("GXB_LITERAL_DSN")
}

func second() (string, bool) {
	return os.LookupEnv("GXB_LOOKUP_DSN")
}
'''})
        self.assertEqual(set(gate_pool.test_environment_reads(root)), {'GXB_LITERAL_DSN', 'GXB_LOOKUP_DSN'})

    def test_single_grouped_and_string_typed_constants_resolve(self):
        root = self.source({'internal/flow/native_test.go': '''package flow_test

import "os"

const singleVariable = "GXB_SINGLE_DSN"

const (
	groupedVariable = "GXB_GROUPED_DSN"
	typedVariable   string = "GXB_TYPED_DSN"
)

func read() []string {
	return []string{os.Getenv(singleVariable), os.Getenv(groupedVariable), os.Getenv(typedVariable)}
}
'''})
        self.assertEqual(set(gate_pool.test_environment_reads(root)),
                         {'GXB_SINGLE_DSN', 'GXB_GROUPED_DSN', 'GXB_TYPED_DSN'})

    def test_a_constant_from_another_test_file_of_the_same_package_resolves(self):
        root = self.source({
            'internal/flow/fixture_test.go': 'package flow_test\n\nconst sharedVariable = "GXB_CROSS_FILE_DSN"\n',
            'internal/flow/native_test.go': 'package flow_test\n\nimport "os"\n\nfunc dsn() string {\n\treturn os.Getenv(sharedVariable)\n}\n',
        })
        self.assertEqual(gate_pool.test_environment_reads(root),
                         {'GXB_CROSS_FILE_DSN': frozenset({'internal/flow/native_test.go'})})

    def test_constants_stay_inside_their_directory_and_package(self):
        root = self.source({
            'internal/flow/inner_test.go': 'package flow\n\nimport "os"\n\nconst innerVariable = "GXB_INNER_DSN"\n\nfunc inner() string {\n\treturn os.Getenv(innerVariable)\n}\n',
            'internal/flow/outer_test.go': 'package flow_test\n\nimport "os"\n\nfunc outer() string {\n\treturn os.Getenv(innerVariable)\n}\n',
            'internal/other/sibling_test.go': 'package other_test\n\nimport "os"\n\nconst innerVariable = "GXB_SIBLING_DSN"\n\nfunc sibling() string {\n\treturn os.Getenv(innerVariable)\n}\n',
        })
        self.assertEqual(gate_pool.test_environment_reads(root),
                         {'GXB_INNER_DSN': frozenset({'internal/flow/inner_test.go'}),
                          'GXB_SIBLING_DSN': frozenset({'internal/other/sibling_test.go'})})

    def test_an_unused_constant_is_not_a_read(self):
        root = self.source({'internal/flow/native_test.go': '''package flow_test

import "os"

const unusedVariable = "GXB_UNUSED_DSN"

func dsn() string {
	return os.Getenv("GXB_USED_DSN")
}
'''})
        self.assertEqual(set(gate_pool.test_environment_reads(root)), {'GXB_USED_DSN'})

    def test_dynamic_and_mutable_arguments_are_never_guessed(self):
        root = self.source({'internal/flow/native_test.go': '''package flow_test

import "os"

var mutableVariable = "GXB_MUTABLE_DSN"

const joinedPrefix = "GXB_"

func dynamic(name string) string {
	return os.Getenv(name)
}

func joined() string {
	return os.Getenv(joinedPrefix + "JOINED_DSN")
}

func mutable() string {
	return os.Getenv(mutableVariable)
}
'''})
        self.assertEqual(gate_pool.test_environment_reads(root), {})

    def test_both_the_census_and_the_clone_assignment_see_the_named_constant(self):
        root = self.source({'internal/flow/native_test.go': '''package flow_test

import "os"

const dsnVariable = "GXB_FLOW_DSN"

func dsn() string {
	return os.Getenv(dsnVariable)
}
'''})
        gate = strict_gate.Gate.__new__(strict_gate.Gate)
        gate.source = root
        gate.orchestration_variables = set()
        gate.census_of_test_variables()
        self.assertIn('GXB_FLOW_DSN', gate.census['dsn'])
        dsn_by_package = gate_pool.dsn_variables_by_package(root)
        self.assertEqual(dsn_by_package, {'internal/flow': frozenset({'GXB_FLOW_DSN'})})
        assignments = gate_preflight.unit_databases('preflight', {'package': './internal/flow', 'unit': 'unit'},
                                                    dsn_by_package)
        self.assertEqual([variable for variable, _ in assignments], ['GXB_FLOW_DSN'])

    def test_the_real_identitylogout_native_discovers_its_dsn(self):
        source = Path(__file__).resolve().parent.parent
        self.assertEqual(gate_pool.test_environment_reads(source).get('GXB_I11A_L6_DSN'),
                         frozenset({'internal/integration/identitylogout/native_test.go'}))
        self.assertEqual(gate_pool.dsn_variables_by_package(source).get('internal/integration/identitylogout'),
                         frozenset({'GXB_I11A_L6_DSN'}))


class CensusClassificationTests(unittest.TestCase):
    """The event baseline census: real producers, not a bare allowlist."""

    def gate(self):
        instance = strict_gate.Gate.__new__(strict_gate.Gate)
        instance.orchestration_variables = set()
        return instance

    def test_the_six_baseline_variables_are_classified_by_their_producers(self):
        gate = self.gate()
        self.assertEqual(gate.variable_class('GXB_ENGINE_DIGEST_WRITE', set()), 'optional_output')
        self.assertEqual(gate.variable_class('GXB_OPERATOR_ADDR', set()), 'child')
        self.assertEqual(gate.variable_class('GXB_OPERATOR_TOKEN', set()), 'child')
        self.assertEqual(gate.variable_class('GXB_PG_TOOLCHAIN', set()), 'machine')
        self.assertEqual(gate.variable_class('GXB_STOCK_BASELINE', set()), 'suite_fixture')
        self.assertEqual(gate.variable_class('GXB_STOCK_SOURCE', set()), 'suite_fixture')

    def test_an_unknown_test_variable_is_still_rejected(self):
        self.assertEqual(self.gate().variable_class('GXB_NOT_REGISTERED_BY_ANY_PRODUCER', set()), 'unclassified')

    def test_an_optional_host_tuning_input_is_an_operator_variable(self):
        self.assertEqual(self.gate().variable_class('GXB_TEST_WAIT_TIMEOUT', set()), 'operator')


class StockFixtureTests(unittest.TestCase):
    def archive(self, root, members):
        archive = root / 'stock.zip'
        with zipfile.ZipFile(archive, 'w') as bundle:
            for name, data in members.items():
                bundle.writestr(name, data)
        return archive

    def checksums(self, root, archive, digest=None):
        sums = root / 'SHA256SUMS'
        value = digest or hashlib.sha256(archive.read_bytes()).hexdigest()
        sums.write_text(f'{value}  {archive.name}\n')
        return sums

    def provision(self, archive, sums, work):
        with mock.patch.object(strict_gate, 'STOCK_ARCHIVE', archive), mock.patch.object(strict_gate, 'STOCK_ARCHIVE_SUMS', sums):
            return strict_gate.stock_fixtures(work)

    def test_stock_fixtures_extract_the_immutable_source_tree(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            archive = self.archive(root, {'assets/src_64/app/common/network/Backend.lua': 'return {}\n',
                                          'assets/src_32/app/common/network/Backend.lua': 'return {}\n'})
            work = root / 'work'
            work.mkdir()
            fixtures = self.provision(archive, self.checksums(root, archive), work)
            self.assertEqual(Path(fixtures['GXB_STOCK_BASELINE']), archive)
            self.assertEqual((Path(fixtures['GXB_STOCK_SOURCE']) / 'app/common/network/Backend.lua').read_text(), 'return {}\n')
            self.assertFalse((Path(fixtures['GXB_STOCK_SOURCE']) / 'src_32').exists())

    def test_an_archive_that_does_not_match_the_committed_digest_is_refused(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            archive = self.archive(root, {'assets/src_64/app/common/network/Backend.lua': 'return {}\n'})
            sums = self.checksums(root, archive, digest='0' * 64)
            work = root / 'work'
            work.mkdir()
            with self.assertRaises(strict_gate.GateFailure):
                self.provision(archive, sums, work)
            self.assertEqual(list(work.iterdir()), [])

    def test_escaping_absolute_and_link_members_are_refused(self):
        outside = Path(tempfile.mkdtemp()) / 'escaped.lua'
        try:
            cases = {
                'traversal': ('assets/src_64/../escaped.lua', 'outside\n', outside.parent / 'escaped.lua'),
                'absolute': ('assets/src_64/' + str(outside), 'outside\n', outside),
                'link': ('assets/src_64/escaped.lua', '/etc/passwd', outside.parent / 'escaped.lua'),
            }
            for name, (member, data, written) in cases.items():
                with self.subTest(name), tempfile.TemporaryDirectory() as directory:
                    root = Path(directory)
                    archive = self.archive(root, {member: data}) if name != 'link' else root / 'stock.zip'
                    if name == 'link':
                        info = zipfile.ZipInfo(member)
                        info.external_attr = (stat.S_IFLNK | 0o777) << 16
                        with zipfile.ZipFile(archive, 'w') as bundle:
                            bundle.writestr(info, data)
                    work = root / 'work'
                    work.mkdir()
                    with self.assertRaises(strict_gate.GateFailure):
                        self.provision(archive, self.checksums(root, archive), work)
                    self.assertFalse(written.exists(), written)
        finally:
            shutil.rmtree(outside.parent, ignore_errors=True)

    def test_a_stale_partial_extraction_is_not_reused(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            archive = self.archive(root, {'assets/src_64/app/common/network/Backend.lua': 'return {}\n',
                                          'assets/src_64/data/tables/misc.lua': 'return {}\n'})
            work = root / 'work'
            stale = work / 'stock_source'
            (stale / 'app/common/network').mkdir(parents=True)
            (stale / 'app/common/network/Backend.lua').write_text('stale\n')
            fixtures = self.provision(archive, self.checksums(root, archive), work)
            source = Path(fixtures['GXB_STOCK_SOURCE'])
            self.assertNotEqual(source, stale)
            self.assertEqual((source / 'app/common/network/Backend.lua').read_text(), 'return {}\n')
            self.assertEqual((source / 'data/tables/misc.lua').read_text(), 'return {}\n')

    def test_the_committed_archive_is_immutable_and_has_the_test_inputs(self):
        self.assertTrue(strict_gate.STOCK_ARCHIVE.is_file(), strict_gate.STOCK_ARCHIVE)
        sums = (strict_gate.WORKSPACE / 'inputs/client_baseline/SHA256SUMS').read_text().splitlines()
        expected = next(line.split()[0] for line in sums if line.endswith('base-apk-lua-decompiled-plaintext.zip'))
        digest = hashlib.sha256(strict_gate.STOCK_ARCHIVE.read_bytes()).hexdigest()
        self.assertEqual(digest, expected)
        with zipfile.ZipFile(strict_gate.STOCK_ARCHIVE) as archive:
            names = set(archive.namelist())
        for member in ('app/common/network/Backend.lua', 'data/tables/misc.lua'):
            self.assertIn(strict_gate.STOCK_SOURCE_MEMBER + member, names)


if __name__ == '__main__':
    unittest.main()
