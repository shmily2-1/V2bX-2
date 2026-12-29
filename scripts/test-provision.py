#!/usr/bin/env python3
"""Loopback panel + real file transactions. systemd/CA/firewalls are simulated, never host-modified."""
import contextlib
import copy
import importlib.util
import io
import json
from types import SimpleNamespace
import os
from pathlib import Path
import subprocess
import socket
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
import provision as p
spec = importlib.util.spec_from_file_location('system_tools', ROOT / 'system-tools.py')
system_tools = importlib.util.module_from_spec(spec)
spec.loader.exec_module(system_tools)


class ProvisionTests(unittest.TestCase):
    def setUp(self):
        # Unit wizard answers must not escape input mocks into a real TTY/getpass.
        self.enterContext(patch.object(p.cfg.sys.stdin, 'isatty', return_value=False))
        self.temp = tempfile.TemporaryDirectory(prefix='v2bx-provision-test-')
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name)
        self.info = {'protocol': 'vless', 'server_port': 443, 'tls': 0}
        self.users, self.status, self.requests = [{'id': 1, 'uuid': 'only-loopback-test'}], 200, []
        owner = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_GET(self):
                from urllib.parse import urlsplit, parse_qs
                parsed = urlsplit(self.path)
                owner.requests.append(parse_qs(parsed.query))
                self.send_response(owner.status)
                if owner.status == 302:
                    self.send_header('Location', '/must-not-follow')
                self.end_headers()
                self.wfile.write(json.dumps(owner.info if parsed.path.endswith('/config') else {'users': owner.users}).encode())

        self.server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.node = {'Core': 'sing', 'ApiHost': 'http://127.0.0.1:' + str(self.server.server_port),
                     'ApiKey': 'test-private&secret', 'NodeID': 1, 'NodeType': 'vless', 'CertConfig': {'CertMode': 'none'}}
        self.document = {'Cores': [{'Type': 'sing'}], 'Nodes': [self.node]}

    def test_extended_protocol_credentials_and_masque_listeners(self):
        self.node.update(Core='sing', NodeType='http')
        self.info = {'protocol': 'http', 'server_port': 1080, 'tls': 0}
        with self.assertRaises(p.ProvisionError):
            p.inspect_node(self.node)
        self.users[0]['password'] = 'local-test-password'
        self.assertEqual(p.inspect_node(self.node)['transports'], ['tcp'])
        self.node.update(Core='xray', NodeType='masque')
        self.info = {'protocol': 'masque', 'server_port': 443}
        self.assertEqual(p.inspect_node(self.node)['transports'], ['udp'])
        self.node['CertConfig']['ALPN'] = ['h2', 'h3']
        self.assertEqual(p.inspect_node(self.node)['transports'], ['tcp', 'udp'])

    def test_xdrive_cannot_be_validated_by_a_tcp_listener(self):
        self.node.update(Core='xray')
        self.info['network'] = 'xdrive'
        with self.assertRaisesRegex(p.ProvisionError, 'XDRIVE'):
            p.inspect_node(self.node)

    def test_http_panel_is_accepted_without_confirmation(self):
        with patch.object(p.cfg, 'ask') as ask:
            self.assertTrue(p.confirm_http_panel(self.document, interactive=True))
            self.assertTrue(p.confirm_http_panel(self.document))
            ask.assert_not_called()


    def test_online_wizard_y_continues_n_finishes_one_node_at_a_time(self):
        answers = []
        for core, node_id, more in [('sing', '21', 'Y'), ('xray', '22', 'N')]:
            answers += [core, self.node['ApiHost'], self.node['ApiKey'],
                        node_id, 'vless', more]
        with patch('builtins.input', side_effect=answers), contextlib.redirect_stdout(io.StringIO()) as output:
            document, insecure = p.wizard()
        self.assertEqual([node['NodeID'] for node in document['Nodes']], [21, 22])
        self.assertEqual([core['Type'] for core in document['Cores']], ['sing', 'xray'])
        self.assertEqual([query['node_id'] for query in self.requests], [['21'], ['22']])
        self.assertTrue(insecure)
        self.assertNotIn(self.node['ApiKey'], output.getvalue())

    def test_online_wizard_n_lowercase_or_default_stops_after_one(self):
        for answer in ('N', 'n', ''):
            with self.subTest(answer=answer):
                answers = ['sing', self.node['ApiHost'], self.node['ApiKey'],
                           '1', 'vless', answer]
                with patch('builtins.input', side_effect=answers), contextlib.redirect_stdout(io.StringIO()):
                    document, _ = p.wizard()
                self.assertEqual(len(document['Nodes']), 1)

    def test_yes_no_prompt_accepts_both_cases_and_reprompts_invalid_choice(self):
        for answer, expected in [('Y', 'y'), ('y', 'y'), ('N', 'n'), ('n', 'n'), ('', 'n')]:
            with self.subTest(answer=answer), patch('builtins.input', return_value=answer) as ask:
                self.assertEqual(p.cfg.choose('是否继续添加节点？', ('y', 'n'), 'n'), expected)
                self.assertIn('(Y/N) [N]', ask.call_args.args[0])
        with patch('builtins.input', side_effect=['invalid', 'Y']), contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(p.cfg.choose('是否继续添加节点？', ('y', 'n'), 'n'), 'y')
        self.assertIn('无效选项', output.getvalue())

    def test_real_panel_query_and_users(self):
        checks = p.preflight(self.document, allow_insecure_panel=True)
        self.assertEqual(checks[0]['port'], 443)
        self.assertEqual(checks[0]['users'], 1)
        self.assertEqual(self.requests[0]['token'], ['test-private&secret'])

    def quick_answers(self, core='', node_id='1'):
        return [core, self.node['ApiHost'], self.node['ApiKey'], node_id]

    def test_quick_wizard_asks_only_four_fields_and_probes_matching_protocol(self):
        with patch('builtins.input', side_effect=self.quick_answers() + ['N']) as ask:
            document = p.quick_wizard()
        self.assertEqual(ask.call_count, 5)
        self.assertEqual([c.args[0].split(': ')[0] for c in ask.call_args_list],
                         ['核心 (xray/sing/hysteria2/tsubasa) [sing]', '面板地址', '面板密钥（不回显）', '节点ID',
                          '是否继续添加节点？ (Y/N) [N]'])
        node = document['Nodes'][0]
        self.assertEqual((node['Core'], node['NodeType'], node['NodeID']), ('sing', 'vless', 1))
        self.assertEqual(node['CertConfig'], {'CertMode': 'none'})
        self.assertEqual([q['node_type'][0] for q in self.requests], ['hysteria', 'vless'])

    def test_quick_tsubasa_wizard_probes_node_and_uses_no_certificate(self):
        self.info = {'protocol': 'tsubasa', 'server_port': 18800, 'transport': 'auto',
                     'masquerade': 'quic', 'sni': 'www.nvidia.com', 'look_target': '',
                     'fec': True, 'fec_target': 0.001, 'tls': 0}
        answers = self.quick_answers(core='tsubasa', node_id='269') + ['N']
        with patch('builtins.input', side_effect=answers) as ask:
            document = p.quick_wizard()
        self.assertEqual(ask.call_count, 5)
        node = document['Nodes'][0]
        self.assertEqual((node['Core'], node['NodeType'], node['NodeID']), ('tsubasa', 'tsubasa', 269))
        self.assertEqual(node['CertConfig'], {'CertMode': 'none'})
        self.assertEqual([core['Type'] for core in document['Cores']], ['tsubasa'])
        self.assertEqual(self.requests[-1]['node_type'], ['tsubasa'])
        check = p.inspect_node(node)
        self.assertEqual((check['protocol'], check['transport'], check['transports']),
                         ('tsubasa', 'udp+tcp', ['udp', 'tcp']))
        self.assertEqual(check['ports'], [18800])

    def test_tsubasa_listener_detection_follows_panel_transport(self):
        self.node.update(Core='tsubasa', NodeType='tsubasa')
        for transport, expected in (('udp', ['udp']), ('faketcp', ['tcp']), ('auto', ['udp', 'tcp'])):
            with self.subTest(transport=transport):
                self.info = {'protocol': 'tsubasa', 'server_port': 18800, 'transport': transport, 'tls': 0}
                self.assertEqual(p.inspect_node(self.node)['transports'], expected)
        self.users = []
        self.document['Cores'] = [{'Type': 'tsubasa'}]
        self.assertEqual(p.preflight(self.document, allow_empty=True, allow_insecure_panel=True)[0]['users'], 0)

    def test_tsubasa_port_range_validation_and_listener_ports(self):
        self.node.update(Core='tsubasa', NodeType='tsubasa')
        self.info = {'protocol': 'tsubasa', 'server_port': 20000, 'transport': 'auto',
                     'ports': '20000-20063', 'tls': 0}
        check = p.inspect_node(self.node)
        self.assertEqual(check['transports'], ['udp', 'tcp'])
        self.assertEqual(check['ports'], list(range(20000, 20064)))
        for bad in ('20000-20064', '20063-20000', '20000-20003,20005', '19999-20001'):
            with self.subTest(ports=bad):
                self.info['ports'] = bad
                with self.assertRaises(p.ProvisionError):
                    p.inspect_node(self.node)

    def test_wait_healthy_checks_every_tsubasa_range_port_and_transport(self):
        self.node.update(Core='tsubasa', NodeType='tsubasa')
        checks = [{'port': 20000, 'ports': [20000, 20001], 'transports': ['udp', 'tcp'],
                   'transport': 'udp+tcp', 'protocol': 'tsubasa',
                   'info': {'protocol': 'tsubasa', 'tls': 0}, 'users': 1}]
        document = {'Nodes': [self.node]}
        lines = [
            'udp UNCONN 0 0 0.0.0.0:20000 0.0.0.0:* users:(("V2bX",pid=123,fd=5))',
            'tcp LISTEN 0 4096 0.0.0.0:20000 0.0.0.0:* users:(("V2bX",pid=123,fd=6))',
            'udp UNCONN 0 0 0.0.0.0:20001 0.0.0.0:* users:(("V2bX",pid=123,fd=7))',
            'tcp LISTEN 0 4096 0.0.0.0:20001 0.0.0.0:* users:(("V2bX",pid=123,fd=8))',
        ]
        clock = [0]
        def tick():
            clock[0] += 10
            return clock[0]
        def fake_run(*args, **kwargs):
            stdout = ('ActiveState=active\nMainPID=123\nInvocationID=inv1\n'
                      if args and args[0] == 'systemctl' else '\n'.join(lines))
            return subprocess.CompletedProcess(args, 0, stdout, '')
        with patch.object(p, 'run', side_effect=fake_run), patch.object(p.time, 'sleep'), \
                patch.object(p.time, 'monotonic', side_effect=tick):
            self.assertEqual(p.wait_healthy(document, checks, 1000), '123')
        del lines[-1]  # remove TCP 20001; wait must fail even though 20000 is fully listening
        clock[0] = 0
        with patch.object(p, 'run', side_effect=fake_run), patch.object(p.time, 'sleep'), \
                patch.object(p.time, 'monotonic', side_effect=tick):
            with self.assertRaisesRegex(p.ProvisionError, '超时'):
                p.wait_healthy(document, checks, 25)

    def test_quick_wizard_adds_multiple_nodes_in_one_deployment_document(self):
        answers = self.quick_answers(node_id='1') + ['Y'] + self.quick_answers(core='xray', node_id='2') + ['N']
        with patch('builtins.input', side_effect=answers) as ask:
            document = p.quick_wizard()
        self.assertEqual(ask.call_count, 10)
        self.assertEqual([node['NodeID'] for node in document['Nodes']], [1, 2])
        self.assertEqual([node['Core'] for node in document['Nodes']], ['sing', 'xray'])
        self.assertEqual([core['Type'] for core in document['Cores']], ['sing', 'xray'])
        self.assertEqual([query['node_id'][0] for query in self.requests], ['1', '1', '2', '2'])

    def test_quick_wizard_can_add_nodes_to_existing_document(self):
        answers = self.quick_answers(core='xray', node_id='2') + ['N']
        with patch('builtins.input', side_effect=answers):
            document = p.quick_wizard(self.document)
        self.assertEqual([node['NodeID'] for node in document['Nodes']], [1, 2])
        self.assertEqual(document['Nodes'][0], self.node)
        self.assertEqual([core['Type'] for core in document['Cores']], ['sing', 'xray'])

    def test_add_node_document_adds_one_node_without_batch_prompt(self):
        with patch('builtins.input', side_effect=self.quick_answers(core='xray', node_id='2')) as ask:
            document = p.add_node_document(self.document)
        self.assertEqual([node['NodeID'] for node in document['Nodes']], [1, 2])
        self.assertEqual(ask.call_count, 4)

    def test_remove_node_document_keeps_remaining_node_and_core(self):
        second = copy.deepcopy(self.node)
        second.update(Core='xray', NodeID=2, ApiHost='https://other.example.test', NodeType='vless')
        document = {'Cores': [{'Type': 'sing'}, {'Type': 'xray'}], 'Nodes': [self.node, second]}
        result = p.remove_node_document(document, 0)
        self.assertEqual([node['NodeID'] for node in result['Nodes']], [2])
        self.assertEqual([core['Type'] for core in result['Cores']], ['xray'])

    def test_remove_last_node_is_rejected(self):
        with self.assertRaisesRegex(p.ProvisionError, '至少保留一个节点'):
            p.remove_node_document(self.document, 0)

    def test_quick_deploy_preflights_and_deploys_all_nodes_together(self):
        answers = self.quick_answers(node_id='1') + ['Y'] + self.quick_answers(node_id='2') + ['N']
        with patch('builtins.input', side_effect=answers):
            document = p.quick_wizard()
        args = SimpleNamespace(public_ip=None, timeout=30, no_enable=False, kill_http_port=False, check_only=False)
        with patch.object(p, 'deploy') as deploy, contextlib.redirect_stdout(io.StringIO()):
            p.quick_deploy(self.base/'config.json', document, None, args)
        self.assertEqual(len(deploy.call_args.args[1]['Nodes']), 2)
        self.assertEqual(len(deploy.call_args.args[2]), 2)

    def test_quick_hysteria2_reads_domain_and_defaults_to_http_without_more_input(self):
        self.info = {'protocol': 'hysteria', 'version': 2, 'server_port': 15000,
                     'server_name': 'p-jp4.example.test', 'ports': '10000-60000'}
        with patch('builtins.input', side_effect=self.quick_answers(node_id='150') + ['', 'N']) as ask:
            document = p.quick_wizard()
        cert = document['Nodes'][0]['CertConfig']
        self.assertEqual(ask.call_count, 6)
        self.assertEqual((cert['CertMode'], cert['CertDomain'], cert['Email']),
                         ('http', 'p-jp4.example.test', ''))
        self.assertTrue(cert['CertFile'].startswith('/etc/V2bX/certs/node-150-'))

    def test_quick_hysteria2_sets_and_clears_sing_masquerade_url(self):
        self.info = {'protocol': 'hysteria', 'version': 2, 'server_port': 15000,
                     'server_name': 'p-jp4.example.test', 'ports': '10000-60000'}
        with patch('builtins.input', side_effect=self.quick_answers(node_id='150') + ['https://www.example.test', 'N']):
            document = p.quick_wizard()
        self.assertEqual(document['Nodes'][0]['Hysteria2MasqueradeURL'], 'https://www.example.test')
        previous = document
        with patch('builtins.input', side_effect=self.quick_answers(node_id='150') + ['-', 'N']):
            cleared = p.quick_wizard(previous)
        self.assertNotIn('Hysteria2MasqueradeURL', cleared['Nodes'][0])

    def test_quick_reality_does_not_create_public_certificate(self):
        self.info.update(tls=2)
        with patch('builtins.input', side_effect=self.quick_answers() + ['N']):
            document = p.quick_wizard()
        self.assertEqual(document['Nodes'][0]['CertConfig'], {'CertMode': 'none'})

    def test_panel_masquerade_skips_prompt_and_removes_stale_local_override(self):
        self.info = {'protocol': 'hysteria', 'version': 2, 'server_port': 443,
                     'server_name': 'node.example.test', 'ports': '443-8000',
                     'masquerade': {'type': 'proxy', 'url': 'https://www.example.test'}}
        self.node.update(NodeType='hysteria', Hysteria2MasqueradeURL='https://old.example.test')
        with patch('builtins.input', side_effect=self.quick_answers() + ['N']) as ask:
            document = p.quick_wizard(self.document)
        self.assertEqual(ask.call_count, 5)
        self.assertNotIn('Hysteria2MasqueradeURL', document['Nodes'][0])
        self.assertEqual(document['Nodes'][0]['CertConfig']['CertDomain'], 'node.example.test')
        self.assertEqual(p.inspect_node(document['Nodes'][0])['info']['ports'], '443-8000')
        self.assertEqual(self.node['Hysteria2MasqueradeURL'], 'https://old.example.test')

    def test_panel_string_masquerade_is_not_replaced_by_local_proxy(self):
        node = {'Hysteria2MasqueradeURL': 'https://old.example.test'}
        with patch.object(p.cfg, 'ask') as ask:
            p.configure_masquerade(node, {'masquerade': {'type': 'string', 'content': 'ready'}})
        ask.assert_not_called()
        self.assertNotIn('Hysteria2MasqueradeURL', node)

    def test_panel_masquerade_invalid_url_is_rejected_without_prompt(self):
        for url in ('ftp://example.test', 'https://user:secret@example.test', ''):
            with self.subTest(url=url), patch.object(p.cfg, 'ask') as ask:
                with self.assertRaises(p.ProvisionError):
                    p.configure_masquerade({}, {'masquerade': {'type': 'proxy', 'url': url}})
                ask.assert_not_called()

    def test_quick_ip_host_falls_back_to_nested_certificate_domain(self):
        self.info.update(tls=1, host='192.0.2.1', tls_settings={'server_name': 'tls.example.test'})
        with patch('builtins.input', side_effect=self.quick_answers() + ['N']):
            document = p.quick_wizard()
        self.assertEqual(document['Nodes'][0]['CertConfig']['CertDomain'], 'tls.example.test')

    def test_quick_tls_domain_uses_nested_settings(self):
        self.info.update(tls=1, tls_settings={'server_name': 'tls.example.test'})
        with patch('builtins.input', side_effect=self.quick_answers() + ['N']):
            document = p.quick_wizard()
        self.assertEqual(document['Nodes'][0]['CertConfig']['CertDomain'], 'tls.example.test')

    def test_quick_missing_domain_prompts_for_certificate_domain(self):
        self.info.update(tls=1)
        with patch('builtins.input', side_effect=self.quick_answers() + ['node.example.test', 'N']) as ask:
            document = p.quick_wizard()
        self.assertEqual(document['Nodes'][0]['CertConfig']['CertDomain'], 'node.example.test')
        self.assertEqual(ask.call_count, 6)

    def test_quick_keeps_other_nodes_settings_and_existing_certificate_paths(self):
        self.info.update(tls=1, server_name='old.example.test')
        cert = {'CertMode': 'dns', 'CertDomain': 'old.example.test', 'Provider': 'provider',
                'Email': 'existing@example.test', 'DNSEnv': {'TEST_TOKEN': 'retained'},
                'CertFile': '/etc/V2bX/cert.pem', 'KeyFile': '/etc/V2bX/key.pem'}
        self.node.update(ReportMinTraffic=23, ListenIP='127.0.0.1', CertConfig=cert)
        other = copy.deepcopy(self.node)
        other.update(NodeID=2, ApiHost='https://other.example.test')
        self.document['Nodes'].append(other)
        self.document['CustomRoot'] = {'retained': True}
        original = copy.deepcopy(self.document)
        with patch('builtins.input', side_effect=self.quick_answers() + ['N']):
            document = p.quick_wizard(self.document)
        self.assertEqual(document, original)
        self.assertEqual(self.document, original)

    def test_quick_adds_new_node_without_deleting_old_node_or_core(self):
        with patch('builtins.input', side_effect=self.quick_answers(core='xray', node_id='2') + ['N']):
            document = p.quick_wizard(self.document)
        self.assertEqual(document['Nodes'][0], self.node)
        self.assertEqual([n['NodeID'] for n in document['Nodes']], [1, 2])
        self.assertEqual([c['Type'] for c in document['Cores']], ['sing', 'xray'])

    def test_quick_certificate_paths_distinguish_panels_with_same_node_id(self):
        self.info.update(tls=1, server_name='tls.example.test')
        with patch('builtins.input', side_effect=self.quick_answers() + ['N']):
            first = p.quick_wizard()['Nodes'][0]
        second = dict(first, ApiHost='https://another.example.test')
        cert = p.automatic_certificate(second, self.info, None)
        self.assertNotEqual(first['CertConfig']['CertFile'], cert['CertFile'])

    def test_quick_incompatible_core_auth_failure_and_bad_id_fail_without_secrets(self):
        with patch('builtins.input', side_effect=self.quick_answers(core='hysteria2')):
            with self.assertRaisesRegex(p.ProvisionError, '不兼容'):
                p.quick_wizard()
        self.status = 403
        with patch('builtins.input', side_effect=self.quick_answers()):
            with self.assertRaises(p.ProvisionError) as error:
                p.quick_wizard()
        self.assertIn('403', str(error.exception))
        self.assertNotIn(self.node['ApiKey'], str(error.exception))
        with patch('builtins.input', side_effect=self.quick_answers(node_id='0')):
            with self.assertRaisesRegex(p.ProvisionError, '节点ID'):
                p.quick_wizard()

    def test_quick_deploy_runs_real_panel_preflight_without_confirmations_or_reminders(self):
        args = SimpleNamespace(public_ip=None, timeout=30, no_enable=False, kill_http_port=False, check_only=False)
        with patch.object(p.cfg, 'ask', side_effect=AssertionError('unexpected fifth prompt')), \
                patch.object(p, 'deploy') as deploy, contextlib.redirect_stdout(io.StringIO()) as out:
            p.quick_deploy(self.base/'config.json', self.document, None, args)
        deploy.assert_called_once()
        self.assertEqual(len(self.requests), 2)
        self.assertIn('配置完成，节点已启动', out.getvalue())
        for text in ('INSECURE-HTTP', 'DEPLOY', '警告', '安全', self.node['ApiKey']):
            self.assertNotIn(text, out.getvalue())

    def test_quick_deploy_preserves_error_and_never_reports_success(self):
        args = SimpleNamespace(public_ip=None, timeout=30, no_enable=False, kill_http_port=False, check_only=False)
        with patch.object(p, 'deploy', side_effect=p.ProvisionError('actual deployment failed')), \
                contextlib.redirect_stdout(io.StringIO()) as out:
            with self.assertRaisesRegex(p.ProvisionError, 'actual deployment failed'):
                p.quick_deploy(self.base/'config.json', self.document, None, args)
        self.assertNotIn('配置完成', out.getvalue())

    def test_quick_check_only_never_deploys(self):
        args = SimpleNamespace(public_ip=None, timeout=30, no_enable=False, kill_http_port=False, check_only=True)
        with patch.object(p, 'deploy') as deploy, contextlib.redirect_stdout(io.StringIO()) as out:
            p.quick_deploy(self.base/'config.json', self.document, None, args)
        deploy.assert_not_called()
        self.assertIn('配置检查通过', out.getvalue())

    def test_quick_port_handling_is_noninteractive_and_does_not_authorize_unknown_kills(self):
        args = SimpleNamespace(public_ip=None, timeout=30, no_enable=False, kill_http_port=False, check_only=False)
        with patch.object(p.HTTPPortLease, 'prepare', return_value=None) as prepare, \
                patch.object(p, 'deploy'), contextlib.redirect_stdout(io.StringIO()):
            p.quick_deploy(self.base/'config.json', self.document, None, args)
        self.assertTrue(prepare.call_args.kwargs['release'])
        self.assertFalse(prepare.call_args.kwargs['interactive'])
        self.assertFalse(prepare.call_args.kwargs['kill'])

    def test_redirect_rejected_without_leaking_token(self):
        self.status = 302
        with self.assertRaises(p.ProvisionError) as error:
            p.inspect_node(self.node)
        self.assertEqual(len(self.requests), 1)
        self.assertNotIn(self.node['ApiKey'], str(error.exception))

    def test_auth_error_is_redacted(self):
        self.status = 403
        with self.assertRaises(p.ProvisionError) as error:
            p.inspect_node(self.node)
        self.assertIn('403', str(error.exception))
        self.assertNotIn('secret', str(error.exception))

    def test_empty_users_explicit_opt_in(self):
        self.users = []
        with self.assertRaises(p.ProvisionError):
            p.preflight(self.document, allow_insecure_panel=True)
        self.node['NodeType'] = 'hysteria'
        self.info.update(protocol='hysteria', version=2)
        self.node['CertConfig'] = {'CertMode':'self', 'CertDomain':'test.invalid', 'CertFile':str(self.base/'cert'), 'KeyFile':str(self.base/'key')}
        self.assertEqual(p.preflight(self.document, allow_empty=True, allow_insecure_panel=True)[0]['users'], 0)

    def test_tls_required_and_reality_does_not_request_cert(self):
        self.info['tls'] = 1
        with self.assertRaises(p.ProvisionError):
            p.preflight(self.document)
        self.info['tls'] = 2
        self.assertEqual(len(p.preflight(self.document, allow_insecure_panel=True)), 1)

    def test_hysteria2_detected_from_version(self):
        self.node['NodeType'] = 'hysteria'
        self.info = {'protocol': 'hysteria', 'version': 2, 'server_port': 443, 'ports': '10000-50000'}
        check = p.inspect_node(self.node)
        self.assertEqual((check['protocol'], check['transport']), ('hysteria2', 'udp'))

    def test_missing_certificate_stops_before_service(self):
        self.info['tls'] = 1
        self.node['CertConfig'] = {'CertMode': 'file', 'CertDomain': 'node.invalid',
                                   'CertFile': str(self.base/'cert.pem'), 'KeyFile': str(self.base/'key.pem')}
        with self.assertRaises(p.ProvisionError):
            p.preflight(self.document)

    def test_wrong_dns_stops_without_ca(self):
        self.info['tls'] = 1
        self.node['CertConfig'] = {'CertMode': 'http', 'CertDomain': 'node.invalid',
                                   'CertFile': str(self.base/'cert.pem'), 'KeyFile': str(self.base/'key.pem')}
        original = socket.getaddrinfo
        def valid_loopback(host, *args, **kwargs):
            if host == 'node.invalid':
                return [(socket.AF_INET, socket.SOCK_STREAM, 6, '', ('127.0.0.1', 80))]
            return original(host, *args, **kwargs)
        with patch.object(p.socket, 'getaddrinfo', side_effect=valid_loopback):
            with self.assertRaisesRegex(p.ProvisionError, '公网IP'):
                p.preflight(self.document, public_ip='192.0.2.1', allow_insecure_panel=True)

    def test_reuse_valid_same_node_certificate_preserves_acme(self):
        cert = {'CertMode': 'http', 'CertDomain': 'node.invalid', 'Email': 'existing@example.test',
                'CertFile': str(self.base/'cert.pem'), 'KeyFile': str(self.base/'key.pem')}
        for key in ('CertFile', 'KeyFile'):
            Path(cert[key]).write_text('fixture; openssl is isolated')
        self.node['CertConfig'] = cert
        with patch.object(p, 'certificate_valid'):
            result = p.reusable_certificate(self.document, self.node, 'node.invalid', 'http', [])
            self.assertEqual(result, cert)
            self.assertIsNot(result, cert)
            self.assertIsNone(p.reusable_certificate(self.document, self.node, 'other.invalid', 'http', []))
            self.assertIsNone(p.reusable_certificate(self.document, self.node, 'node.invalid', 'dns', []))
            self.assertIsNone(p.reusable_certificate(self.document, dict(self.node, NodeID=2), 'node.invalid', 'http', []))
            self.assertIsNone(p.reusable_certificate(self.document, dict(self.node, ApiHost='https://other.invalid'), 'node.invalid', 'http', []))
            self.assertIsNone(p.reusable_certificate(self.document, self.node, 'node.invalid', 'http', [self.node]))

    def test_invalid_existing_certificate_is_not_reused(self):
        self.node['CertConfig'] = {'CertMode': 'http', 'CertDomain': 'node.invalid',
                                  'CertFile': str(self.base/'cert'), 'KeyFile': str(self.base/'key')}
        for key in ('CertFile', 'KeyFile'):
            Path(self.node['CertConfig'][key]).touch()
        with patch.object(p, 'certificate_valid', side_effect=p.ProvisionError('invalid')):
            self.assertIsNone(p.reusable_certificate(self.document, self.node, 'node.invalid', 'http', []))

    def test_wizard_reuses_certificate_without_asking_for_acme_email(self):
        self.info.update(tls=1, server_name='node.invalid')
        cert = {'CertMode': 'http', 'CertDomain': 'node.invalid', 'Email': 'retained@example.test',
                'CertFile': str(self.base/'cert'), 'KeyFile': str(self.base/'key')}
        answers = ['sing', self.node['ApiHost'], self.node['ApiKey'], '1', 'vless', '', '', 'N']
        with patch.object(p, 'reusable_certificate', return_value=copy.deepcopy(cert)), patch('builtins.input', side_effect=answers):
            document, _ = p.wizard(self.document)
        self.assertEqual(document['Nodes'][0]['CertConfig'], cert)

    def test_valid_existing_http_certificate_does_not_require_free_port(self):
        self.info['tls'] = 1
        self.node['CertConfig'] = {'CertMode': 'http', 'CertDomain': 'node.invalid',
                                  'CertFile': str(self.base/'cert'), 'KeyFile': str(self.base/'key')}
        for key in ('CertFile', 'KeyFile'):
            Path(self.node['CertConfig'][key]).touch()
        with patch.object(p, 'certificate_valid'), patch.object(p, 'run', return_value=subprocess.CompletedProcess([], 0, '', '')), patch.object(p, 'http_port_free') as probe:
            checks = p.preflight(self.document, allow_insecure_panel=True)
        self.assertFalse(checks[0].get('http_challenge'))
        probe.assert_not_called()

    def test_busy_http_port_only_deferred_with_explicit_preflight_mode(self):
        self.info['tls'] = 1
        self.node['CertConfig'] = {'CertMode': 'http', 'CertDomain': 'node.invalid',
                                  'CertFile': str(self.base/'cert'), 'KeyFile': str(self.base/'key')}
        resolved = [(socket.AF_INET, socket.SOCK_STREAM, 6, '', ('192.0.2.1', 80))]
        with patch.object(p, 'inspect_node', return_value={'info': self.info, 'protocol': 'vless', 'transport': 'tcp', 'port': 443, 'users': 1}), patch.object(p.socket, 'getaddrinfo', return_value=resolved), patch.object(p, 'http_port_free', return_value=False):
            with self.assertRaisesRegex(p.ProvisionError, '临时释放'):
                p.preflight(self.document, allow_insecure_panel=True)
            checks = p.preflight(self.document, allow_insecure_panel=True, allow_busy_http=True)
        self.assertTrue(checks[0]['http_challenge'])

    def deployment(self, failure=False, existing=True, interruption=False, lease=None):
        path = self.base/'config.json'
        old = b'{"Cores": [{"Type": "sing"}], "Nodes": [], "preserve":"original bytes"}\n' if existing else None
        if existing:
            path.write_bytes(old)
        calls = []

        def fake_run(*args, **kwargs):
            calls.append(args)
            output = ''
            code = 0
            if args[1:2] == ('is-active',):
                code = 0 if existing else 3
            if args[1:2] == ('is-enabled',):
                code = 1
            if args[1:2] == ('show',):
                output = '{ path=/usr/local/bin/V2bX ; argv[]=V2bX server --config ' + str(path) + ' ; }'
            return subprocess.CompletedProcess(args, code, output, '')

        def ready(*_):
            self.assertEqual(json.loads(path.read_bytes()), self.document)
            if os.name != 'nt':
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            if interruption:
                raise KeyboardInterrupt()
            if failure:
                raise p.ProvisionError('simulated CA failure; no real CA contacted')
            return '12345'

        dropin = self.base/'dropin.conf'
        with patch.object(p, 'DROPIN', dropin), patch.object(p, 'run', side_effect=fake_run), patch.object(p, 'wait_healthy', side_effect=ready):
            if failure or interruption:
                with self.assertRaises((p.ProvisionError, KeyboardInterrupt)):
                    p.deploy(path, self.document, [{'users':1}], old, 30, True, lease)
            else:
                p.deploy(path, self.document, [{'users':1}], old, 30, True, lease)
        self.assertFalse(dropin.exists())
        if failure or interruption:
            if existing:
                self.assertEqual(json.loads(path.read_bytes()), json.loads(old))
            else:
                self.assertFalse(path.exists())
        else:
            self.assertEqual(json.loads(path.read_bytes()), self.document)
            self.assertIn(('systemctl', 'enable', p.SERVICE), calls)
        self.assertLess(calls.index(('systemctl','stop',p.SERVICE)), calls.index(('systemctl','start',p.SERVICE)))

    def test_deploy_success_real_atomic_files(self):
        self.deployment()

    def test_deploy_failure_restores_existing(self):
        self.deployment(failure=True)

    def test_first_deploy_failure_removes_config(self):
        self.deployment(failure=True, existing=False)

    def test_interruption_rolls_back(self):
        self.deployment(interruption=True)

    def test_port_lease_restored_after_success_failure_and_interruption(self):
        from unittest.mock import Mock
        for options in ({}, {'failure': True}, {'interruption': True}):
            with self.subTest(options=options):
                lease = Mock()
                self.deployment(lease=lease, **options)
                lease.release.assert_called_once()
                lease.restore.assert_called()


class MaintenanceTests(unittest.TestCase):
    @unittest.skipIf(system_tools.fcntl is None, 'requires Linux flock')
    def test_committed_rule_is_not_removed_by_scheduled_rollback(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)/'state.json'
            path.write_text(json.dumps({'tag':'test', 'backend':'nft'}))
            system_tools.commit_rules(path)
            with patch.object(system_tools, 'run') as run:
                system_tools.rollback(path, scheduled=True)
                run.assert_not_called()
            self.assertTrue(path.exists())
            response = subprocess.CompletedProcess([],0,'{"nftables":[]}', '')
            with patch.object(system_tools, 'run', return_value=response):
                system_tools.rollback(path)
            self.assertFalse(path.exists())

    def test_bbr_never_reads_confirmation_input(self):
        result = subprocess.CompletedProcess([],0,'bbr\n','')
        with patch.object(system_tools,'run',return_value=result) as run, \
             patch.object(system_tools.shutil, 'which', return_value=None), \
             patch('builtins.input') as prompt:
            with self.assertRaises(RuntimeError):
                system_tools.bbr()
            self.assertEqual(run.call_count,1)
            self.assertEqual(run.call_args.args,('sysctl','-n','net.ipv4.tcp_congestion_control'))
            prompt.assert_not_called()

    def test_open_ports_never_reads_confirmation_input(self):
        with patch.object(system_tools,'run') as run, \
             patch.object(system_tools.shutil, 'which', return_value=None), \
             patch('builtins.input') as prompt:
            with self.assertRaises(RuntimeError):
                system_tools.open_ports()
            prompt.assert_not_called()

    def test_nft_all_input_chains_and_no_nat_flush(self):
        data = {'nftables':[{'chain':{'family':'inet','table':'a','name':'input','hook':'input','type':'filter'}},
                             {'chain':{'family':'ip','table':'b','name':'in','hook':'input','type':'filter'}},
                             {'chain':{'family':'ip','table':'v2bx_hop_test','name':'nat','hook':'prerouting','type':'nat'}}]}
        with patch.object(system_tools,'run',return_value=subprocess.CompletedProcess([],0,json.dumps(data),'')):
            _, script = system_tools.nft_plan('test-rule')
        self.assertEqual(script.count('insert rule'),2)
        self.assertNotIn('v2bx_hop',script)
        self.assertNotIn('flush',script)

    def test_nft_preinput_filters_refused(self):
        data = {'nftables':[{'chain':{'family':'inet','table':'a','name':'raw','hook':'prerouting','type':'filter'}}]}
        with patch.object(system_tools,'run',return_value=subprocess.CompletedProcess([],0,json.dumps(data),'')):
            with self.assertRaises(RuntimeError):
                system_tools.nft_plan('test')


if __name__ == '__main__':
    unittest.main()
