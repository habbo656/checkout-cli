"""Tests token_proxy.py against a local stand-in for api.anthropic.com."""
import http.client
import http.server
import threading
import unittest

import token_proxy


class Upstream(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"]))
        self.server.requests.append((self.path, dict(self.headers.items()), body))
        self.send_response(429)
        self.send_header("retry-after", "7")
        self.end_headers()
        self.wfile.write(b"first ")
        self.wfile.flush()
        self.server.release.wait(5)
        self.wfile.write(b"second")

    def log_message(self, *args):
        pass


class TokenProxyTest(unittest.TestCase):
    def setUp(self):
        self.upstream = self.start(http.server.ThreadingHTTPServer(("127.0.0.1", 0), Upstream))
        self.upstream.requests = []
        self.upstream.release = threading.Event()
        port = self.upstream.server_port
        self.proxy = self.start(token_proxy.serve("secret", lambda: http.client.HTTPConnection("127.0.0.1", port)))

    def start(self, server):
        threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        return server

    def request(self, method, path, body=None, headers={}):
        connection = http.client.HTTPConnection("127.0.0.1", self.proxy.server_port, timeout=5)
        self.addCleanup(connection.close)
        connection.request(method, path, body=body, headers=headers)
        return connection.getresponse()

    def test_replaces_the_placeholder_and_streams_the_answer(self):
        response = self.request("POST", "/v1/messages?beta=true", b"question", {
            "Authorization": "Bearer placeholder", "x-api-key": "placeholder", "anthropic-beta": "some-beta"})
        self.assertEqual((response.status, response.getheader("retry-after")), (429, "7"))
        self.assertEqual(response.read1(100), b"first ")  # before the answer is complete
        self.upstream.release.set()
        self.assertEqual(response.read(), b"second")
        [(path, headers, body)] = self.upstream.requests
        self.assertEqual((path, body), ("/v1/messages?beta=true", b"question"))
        self.assertEqual(headers["Authorization"], "Bearer secret")
        self.assertEqual(headers["anthropic-beta"], "some-beta")
        self.assertNotIn("x-api-key", headers)

    def test_forwards_nothing_but_model_requests(self):
        for method, path in [("POST", "/v1/files"), ("POST", "/api/oauth/claude_cli/create_api_key"),
                             ("POST", "https://example.com/v1/messages"), ("POST", "/v1/messages/../files"),
                             ("GET", "/v1/messages"), ("HEAD", "/v1/models"), ("DELETE", "/v1/messages")]:
            with self.subTest(method=method, path=path):
                self.assertEqual(self.request(method, path, b"" if method == "POST" else None).status, 404)
        self.assertEqual(self.upstream.requests, [])

    def test_reports_an_unreachable_api(self):
        self.proxy.connect = lambda: http.client.HTTPConnection("127.0.0.1", 1, timeout=1)
        self.assertEqual(self.request("POST", "/v1/messages", b"x").status, 502)


if __name__ == "__main__":
    unittest.main()
