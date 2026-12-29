import contextlib
import importlib.util
import io
import json
from pathlib import Path
import struct
import tempfile
import unittest
from unittest import mock
from types import SimpleNamespace

spec=importlib.util.spec_from_file_location('r5_single_host',Path(__file__).with_name('r5_single_host.py'))
r5=importlib.util.module_from_spec(spec);spec.loader.exec_module(r5)


class LocalHostTests(unittest.TestCase):
 def fixture(self,directory,lag=27000,rejects=0):
  phase={'phase':2,'start_ns':1000000000,'planned':1000,'offered':1000,'duplicate_callbacks':0,'unique_success':1000-rejects,'pending':0,'unoffered':0,'direct_rejects':rejects,'last_offer_slip_ns':max(0,lag-1000000)}
  manifest={'generator':[phase],'config':{'duration_ns':1000000000,'rate_per_second':1000},'error':'','recorder':{'attempted':1000,'recorded':1000,'dropped':0,'write_errors':0}}
  (directory/'manifest.json').write_text(json.dumps(manifest))
  with (directory/'events.bin').open('wb') as f:
   f.write(struct.pack('<8sII',b'NETAR5EV',1,64))
   for k in range(1000):
    plan=1000000000+k*1000000
    f.write(r5.EVENT.pack(k,0,2,0,1,0,1,k+1,1024,plan+lag,1700000000000000000+plan,plan,0))
 def test_exact_field_offsets_and_conservative_quantile(self):
  with tempfile.TemporaryDirectory() as name:
   d=Path(name);self.fixture(d)
   row=r5.offer_metrics(d)
   self.assertEqual(row['lag_p99_upper_ns'],27000)
   self.assertEqual(row['offered_each_second'],[1000])
   self.assertEqual(row['local_generator_gate'],'PASS_OBSERVED_LOCAL_RUN')
   self.assertTrue(row['all_success'])
 def test_rejections_do_not_become_generator_lag(self):
  with tempfile.TemporaryDirectory() as name:
   d=Path(name);self.fixture(d,rejects=500);row=r5.offer_metrics(d)
   self.assertEqual(row['local_generator_gate'],'PASS_OBSERVED_LOCAL_RUN')
   self.assertFalse(row['all_success']);self.assertEqual(row['direct_rejects'],500)
 def test_large_lag_tail_and_end_slip_invalidate_gate(self):
  with tempfile.TemporaryDirectory() as name:
   d=Path(name);self.fixture(d,lag=500000000);row=r5.offer_metrics(d)
   self.assertIsNone(row['lag_p99_upper_ns']);self.assertEqual(row['lag_above_10ms'],1000)
   self.assertEqual(row['local_generator_gate'],'NOT_QUALIFIED');self.assertEqual(row['offered_after_measurement'],500)
 def test_zero_storage_does_not_admit_full_campaign(self):
  row=r5.budget(253000000000,132000000000)
  self.assertFalse(row['full_matrix_fits'])
  self.assertEqual(row['complete_matrix_raw_bytes'],1119360000000)
  self.assertEqual(row['durability_scratch_budget_bytes'],691200000000)
 def test_raw_truncation_is_not_silently_accepted(self):
  with tempfile.TemporaryDirectory() as name:
   d=Path(name);self.fixture(d)
   with (d/'events.bin').open('ab') as f:f.write(b'x')
   with self.assertRaises(ValueError):r5.offer_metrics(d)

 def assessment(self,lag=27000,rejects=0,mutate=None,reconciliation=None,dry=True):
  with tempfile.TemporaryDirectory() as name:
   d=Path(name);self.fixture(d,lag=lag,rejects=rejects)
   if mutate:mutate(d)
   row=r5.offer_metrics(d)
   return row,r5.local_assessment(row,reconciliation,dry=dry)
 def change_manifest(self,directory,phase=None,recorder=None,error=None):
  p=directory/'manifest.json';data=json.loads(p.read_text())
  if phase:data['generator'][0].update(phase)
  if recorder:data['recorder'].update(recorder)
  if error is not None:data['error']=error
  p.write_text(json.dumps(data))
 def reconciliation(self,**failures):
  counts={key:0 for key in (*r5.HEALTH_FAILURE_COUNTS,'unoffered','without_result')}
  counts.update(failures)
  return {'raw_acquisition':{'verified':True},'streams':[{'phase_code':2,'direction_code':0,'event_reconciliation_complete':True,'counts':counts}]}
 def test_assessment_has_three_independent_axes_without_qualification(self):
  _,a=self.assessment()
  self.assertEqual([a[k]['verdict'] for k in ('capture','pacing','health')],['CHECKS_PASSED','CONFORMS_LOCAL_CHECKS','NO_FAILURES_OBSERVED'])
  self.assertEqual(a['r5_qualification'],'NOT_ESTABLISHED');self.assertEqual(a['performance_gate'],'DISABLED')
  self.assertIn('no TCP',a['health']['scope'])
 def test_lag_failure_does_not_invalidate_capture_or_invent_health_failure(self):
  row,a=self.assessment(lag=250000)
  self.assertEqual(row['local_generator_gate'],'NOT_QUALIFIED')
  self.assertEqual(a['capture']['verdict'],'CHECKS_PASSED')
  self.assertEqual(a['pacing']['verdict'],'DOES_NOT_CONFORM');self.assertIn('P99_EXCEEDS_100US',a['pacing']['reasons'])
  self.assertEqual(a['health']['verdict'],'NO_FAILURES_OBSERVED')
 def test_rejects_do_not_invalidate_capture_or_pacing(self):
  row,a=self.assessment(rejects=500)
  self.assertEqual(row['local_generator_gate'],'PASS_OBSERVED_LOCAL_RUN')
  self.assertEqual(a['capture']['verdict'],'CHECKS_PASSED');self.assertEqual(a['pacing']['verdict'],'CONFORMS_LOCAL_CHECKS')
  self.assertEqual(a['health']['verdict'],'FAILURES_OBSERVED');self.assertEqual(a['health']['counts']['direct_rejects'],500)
 def test_lag_and_health_failures_remain_separate(self):
  _,a=self.assessment(lag=250000,rejects=1)
  self.assertEqual(a['capture']['verdict'],'CHECKS_PASSED')
  self.assertEqual(a['pacing']['verdict'],'DOES_NOT_CONFORM');self.assertEqual(a['health']['verdict'],'FAILURES_OBSERVED')
 def test_capture_gaps_never_produce_a_pacing_or_health_pass(self):
  cases=[({'dropped':1,'attempted':1001},None,'RECORDER_DROPS'),({'write_errors':1},None,'RECORDER_WRITE_ERRORS'),({'attempted':1001},None,'RECORDER_ACCOUNTING_MISMATCH'),({'recorded':999,'attempted':999},None,'RAW_RECORD_COUNT_MISMATCH'),({},'interrupted','RUN_ERROR')]
  for recorder,error,reason in cases:
   with self.subTest(reason=reason):
    _,a=self.assessment(mutate=lambda d:self.change_manifest(d,recorder=recorder,error=error))
    self.assertEqual(a['capture']['verdict'],'INCOMPLETE_EVIDENCE');self.assertIn(reason,a['capture']['reasons'])
    self.assertEqual(a['pacing']['verdict'],'INCOMPLETE_EVIDENCE');self.assertEqual(a['health']['verdict'],'INCOMPLETE_EVIDENCE')
 def test_observed_reject_survives_recorder_failure(self):
  _,a=self.assessment(rejects=1,mutate=lambda d:self.change_manifest(d,recorder={'write_errors':1}))
  self.assertEqual(a['capture']['verdict'],'INCOMPLETE_EVIDENCE');self.assertEqual(a['health']['verdict'],'FAILURES_OBSERVED')
 def test_source_offer_accounting_mismatch_is_incomplete(self):
  _,a=self.assessment(mutate=lambda d:self.change_manifest(d,phase={'offered':999}))
  self.assertIn('SOURCE_OFFER_COUNT_MISMATCH',a['capture']['reasons'])
  self.assertEqual(a['health']['verdict'],'INCOMPLETE_EVIDENCE')
 def test_pending_results_are_not_proved_loss_or_success(self):
  _,a=self.assessment(mutate=lambda d:self.change_manifest(d,phase={'unique_success':999,'pending':1}))
  self.assertEqual(a['health']['verdict'],'INCOMPLETE_EVIDENCE');self.assertIn('SOURCE_RESULTS_PENDING',a['health']['reasons'])
 def test_source_duplicate_callback_remains_a_health_failure(self):
  _,a=self.assessment(mutate=lambda d:self.change_manifest(d,phase={'duplicate_callbacks':1}))
  self.assertEqual(a['health']['verdict'],'FAILURES_OBSERVED');self.assertIn('SOURCE_DUPLICATE_CALLBACKS',a['health']['reasons'])
 def test_tcp_requires_raw_and_event_reconciliation(self):
  for data in (None,{'raw_acquisition':{'verified':True},'streams':[]}):
   with self.subTest(data=data):
    _,a=self.assessment(dry=False,reconciliation=data)
    self.assertEqual(a['capture']['verdict'],'INCOMPLETE_EVIDENCE');self.assertEqual(a['health']['verdict'],'INCOMPLETE_EVIDENCE')
 def test_tcp_reconciled_measurement_is_local_only(self):
  _,a=self.assessment(dry=False,reconciliation=self.reconciliation())
  self.assertEqual(a['capture']['verdict'],'CHECKS_PASSED');self.assertEqual(a['health']['verdict'],'NO_FAILURES_OBSERVED')
  self.assertEqual(a['r5_qualification'],'NOT_ESTABLISHED')
 def test_every_reconciled_health_failure_survives_pacing_failure(self):
  for key in r5.HEALTH_FAILURE_COUNTS:
   with self.subTest(key=key):
    _,a=self.assessment(lag=250000,dry=False,reconciliation=self.reconciliation(**{key:1}))
    self.assertEqual(a['pacing']['verdict'],'DOES_NOT_CONFORM')
    self.assertEqual(a['health']['verdict'],'FAILURES_OBSERVED');self.assertIn(key,a['health']['reasons'])
 def test_timeout_survives_incomplete_reconciliation(self):
  data=self.reconciliation(timeouts=1);data['raw_acquisition']['verified']=False
  data['streams'][0]['event_reconciliation_complete']=False
  _,a=self.assessment(dry=False,reconciliation=data)
  self.assertEqual(a['capture']['verdict'],'INCOMPLETE_EVIDENCE')
  self.assertEqual(a['health']['verdict'],'FAILURES_OBSERVED');self.assertEqual(a['health']['counts']['timeouts'],1)
 def test_missing_or_invalid_health_counts_are_not_zero(self):
  for value in (None,True,-1):
   with self.subTest(value=value):
    data=self.reconciliation();data['streams'][0]['counts']['timeouts']=value
    _,a=self.assessment(dry=False,reconciliation=data)
    self.assertEqual(a['health']['verdict'],'INCOMPLETE_EVIDENCE');self.assertIsNone(a['health']['counts']['timeouts'])
 def test_unoffered_or_missing_results_are_not_definite_losses(self):
  for key in ('unoffered','without_result'):
   with self.subTest(key=key):
    _,a=self.assessment(dry=False,reconciliation=self.reconciliation(**{key:1}))
    self.assertEqual(a['health']['verdict'],'INCOMPLETE_EVIDENCE');self.assertIn(key,a['health']['reasons'])
 def test_pacing_threshold_and_legacy_gate_are_unchanged(self):
  for lag,verdict,legacy in [(100000,'CONFORMS_LOCAL_CHECKS','PASS_OBSERVED_LOCAL_RUN'),(100001,'DOES_NOT_CONFORM','NOT_QUALIFIED')]:
   with self.subTest(lag=lag):
    row,a=self.assessment(lag=lag)
    self.assertEqual(a['pacing']['verdict'],verdict);self.assertEqual(row['local_generator_gate'],legacy)
    self.assertEqual(row['r5_pacing_checks']['p99_max_ns'],100000)
  for slip,verdict in [(1000000,'CONFORMS_LOCAL_CHECKS'),(1000001,'DOES_NOT_CONFORM')]:
   with self.subTest(slip=slip):
    _,a=self.assessment(mutate=lambda d:self.change_manifest(d,phase={'last_offer_slip_ns':slip}))
    self.assertEqual(a['pacing']['verdict'],verdict)

 def test_main_serializes_three_axes_without_executing_a_binary(self):
  with tempfile.TemporaryDirectory() as name:
   root=Path(name);(root/'artifacts').mkdir()
   binary=root/'fake-binary';binary.write_bytes(b'not executable')
   output=root/'artifacts'/'mock-run';stdout=io.StringIO()
   def run(command,**kwargs):
    source=Path(next(a.split('=',1)[1] for a in command if a.startswith('--output=')))
    source.mkdir();self.fixture(source,lag=250000,rejects=1)
    return SimpleNamespace(returncode=0)
   argv=['r5_single_host.py','--mode=qualify','--seconds=1','--repetitions=1','--binary='+str(binary),'--output='+str(output)]
   with mock.patch.object(r5,'ROOT',root),mock.patch('sys.argv',argv),mock.patch.object(r5.shutil,'disk_usage',return_value=SimpleNamespace(free=2_000_000_000_000)),mock.patch.object(r5.subprocess,'check_output',return_value=b'fixture-head\n'),mock.patch.object(r5.subprocess,'run',side_effect=run) as execute,contextlib.redirect_stdout(stdout):
    r5.main()
   execute.assert_called_once()
   result=json.loads((output/'result.json').read_text());progress=json.loads(stdout.getvalue())
   a=result['runs'][0]['local_assessment']
   self.assertEqual(a['capture']['verdict'],'CHECKS_PASSED');self.assertEqual(a['pacing']['verdict'],'DOES_NOT_CONFORM')
   self.assertEqual(a['health']['verdict'],'FAILURES_OBSERVED');self.assertEqual(a['r5_qualification'],'NOT_ESTABLISHED')
   for axis in ('capture','pacing','health'):self.assertEqual(progress[axis],a[axis]['verdict'])
   self.assertEqual(progress['generator'],'NOT_QUALIFIED')

if __name__=='__main__':unittest.main()
