import importlib.util
import json
from pathlib import Path
import struct
import tempfile
import unittest

spec=importlib.util.spec_from_file_location('r5_single_host',Path(__file__).with_name('r5_single_host.py'))
r5=importlib.util.module_from_spec(spec);spec.loader.exec_module(r5)


class LocalHostTests(unittest.TestCase):
 def fixture(self,directory,lag=27000,rejects=0):
  phase={'phase':2,'start_ns':1000000000,'planned':1000,'unique_success':1000-rejects,'pending':0,'unoffered':0,'direct_rejects':rejects,'last_offer_slip_ns':max(0,lag-1000000)}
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

if __name__=='__main__':unittest.main()
