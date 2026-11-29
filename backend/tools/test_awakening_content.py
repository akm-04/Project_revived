import copy
import os
from pathlib import Path
import unittest
from unittest.mock import patch
import generate_builtin_content as gen
from awakening_content import build_awakening, build_event_entitlements

class AwakeningCompilerTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        archive=os.environ.get('GXB_R4A_SOURCE_ARCHIVE')
        if not archive: raise unittest.SkipTest('exact source archive not supplied')
        cls.blobs=gen.SourceArchive(Path(archive)).read_verified()

    def test_source_chains_and_blood_navigation(self):
        c=build_awakening(self.blobs,gen.parse_generated_lua_table)
        rows={r['id']:r for r in c['definitions']}
        self.assertEqual(len(rows),667)
        self.assertEqual(rows[1197001]['next'],1197003)
        self.assertEqual(rows[1197003]['previous'],1197002)
        self.assertEqual(rows[2001001]['routes'],[1300003])
        self.assertEqual(len([r for r in c['drops'] if r['mission']==2001001]),271)
        self.assertEqual(c['wish_item'],50005037)

    def test_bundle_rejects_awakening_template_outside_canonical_owner(self):
        content=build_awakening(self.blobs,gen.parse_generated_lua_table)
        content['definitions'][0]['after']=999999999
        with patch.object(gen,'build_awakening',return_value=content),self.assertRaisesRegex(gen.CompileError,'Unqualified awakening Character template'):
            gen.build_artifacts(self.blobs,gen.EXPECTED_SOURCE_ARCHIVE_SHA256)

    def test_rejects_broken_chain_rate_and_eligibility(self):
        for path,key,value in [('bloodline_incubus_monster','id','9999999'),('awaken_mission','next_task_id','9999999'),('campaign_dropbox','increase_rate','10000'),('misc','value','91')]:
            source=self.blobs['data/tables/'+path+'.lua'].data
            rows=copy.deepcopy(gen.parse_generated_lua_table(source))
            if path=='bloodline_incubus_monster': row=rows[0]
            elif path=='awaken_mission': row=next(r for r in rows if r['stage']=='1')
            elif path=='misc': row=next(r for r in rows if r['key']=='awaken_open_level')
            else:
                used=next(r['box'] for r in build_awakening(self.blobs,gen.parse_generated_lua_table)['drops'] if r['rate']==6666)
                row=next(r for r in rows if int(r['dropbox_id'])==used)
            row[key]=value
            def parse(data): return rows if data==source else gen.parse_generated_lua_table(data)
            with self.subTest(path=path),self.assertRaises(ValueError):build_awakening(self.blobs,parse)

    def test_event_entitlement_rows_and_mutations(self):
        artifacts=gen.build_artifacts(self.blobs,gen.EXPECTED_SOURCE_ARCHIVE_SHA256)
        awakening=artifacts['objective_catalog.json']['awakening']
        rows=awakening['event_entitlements']
        self.assertEqual(len(rows),12)
        self.assertEqual([r['mission_id'] for r in rows],[1157001,1158001,1258001,1260001,1262001,2122001,2157001,2158001,2190001,2200001,2232001,2258001])
        self.assertTrue(next(r for r in rows if r['mission_id']==1258001)['restore_after_give_up'])
        self.assertEqual([r['mission_id'] for r in rows if r['restore_after_give_up']],[1258001])
        definitions={d['id']:d for d in awakening['definitions']}
        stacks={r['item_id'] for r in artifacts['resource_catalog.json']['resources'] if r.get('class')=='STACK_ITEM' and r.get('settlement_activation')=='ENABLED_R4'}
        components={}
        for edge in sorted(artifacts['equipment_primitives_catalog.json']['recipe_edges'],key=lambda e:(e['parent_item_id'],e['ordinal'])):
            components.setdefault(edge['parent_item_id'],[]).append(edge['component_item_id'])
        build_event_entitlements(definitions,stacks,components)
        blood=next(r for r in rows if r['awake_type']==2)
        def mutated(mutate,definitions=definitions):
            bad=copy.deepcopy(rows)
            mutate(bad)
            return lambda:build_event_entitlements(definitions,stacks,components,rows=bad)
        cases={
            'wrong gear':mutated(lambda bad:bad[0].__setitem__('exclusive_gear_item',999999)),
            'not a stack':mutated(lambda bad:bad[0].__setitem__('intermediate_item',999999)),
            'type1 material drift':mutated(lambda bad:bad[0].__setitem__('intermediate_item',50001524)),
            'type2 not first component':mutated(lambda bad:next(r for r in bad if r['mission_id']==blood['mission_id']).__setitem__('intermediate_item',components[blood['exclusive_gear_item']][1])),
            'wrong stage':mutated(lambda bad:bad[0].__setitem__('mission_id',1001003)),
        }
        drifted=copy.deepcopy(definitions)
        drifted[blood['mission_id']]['material']=123
        cases['type2 material nonzero']=mutated(lambda bad:None,definitions=drifted)
        for name,run in cases.items():
            with self.subTest(name=name),self.assertRaises(ValueError):
                run()

if __name__=='__main__':unittest.main()
