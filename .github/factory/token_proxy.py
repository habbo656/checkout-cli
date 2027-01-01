"""Adds the Claude token to the requests of an agent, so that the agent never has the token.

Listens on a free port of 127.0.0.1 and writes the port to the file given as argument. Only model
requests are forwarded, and only to api.anthropic.com. Needs CLAUDE_CODE_OAUTH_TOKEN.
"""
import http.client
import http.server
import os
import sys

ALLOWED = {"/v1/messages", "/v1/messages/count_tokens"}
# Set anew for each connection, or replaced by the token.
DROP = {"host", "authorization", "x-api-key", "connection", "keep-alive", "content-length", "transfer-encoding"}


def connect():
    return http.client.HTTPSConnection("api.anthropic.com", timeout=600)


class Handler(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path.split("?")[0] not in ALLOWED:
            return self.refuse(404)
        length = self.headers.get("Content-Length", "")
        if not length.isdecimal():
            return self.refuse(411)
        body = self.rfile.read(int(length))
        headers = {k: v for k, v in self.headers.items() if k.lower() not in DROP}
        headers["Authorization"] = "Bearer " + self.server.token
        upstream = self.server.connect()
        try:
            try:
                upstream.request("POST", self.path, body=body, headers=headers)
                response = upstream.getresponse()
            except (OSError, http.client.HTTPException) as error:
                print(f"token proxy: {type(error).__name__}", file=sys.stderr, flush=True)
                return self.refuse(502)
            self.send_response(response.status)
            for name, value in response.getheaders():
                if name.lower() not in DROP:
                    self.send_header(name, value)
            self.end_headers()
            # read1 passes on each part of a streamed answer as it arrives.
            while chunk := response.read1(65536):
                self.wfile.write(chunk)
        except ConnectionError:
            pass  # the agent hung up
        finally:
            upstream.close()

    def refuse(self, status):
        self.send_response(status)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def do_GET(self):
        self.refuse(404)

    do_HEAD = do_PUT = do_PATCH = do_DELETE = do_GET

    def log_message(self, *args):
        pass


def serve(token, connect=connect):
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    server.token = token
    server.connect = connect
    return server


if __name__ == "__main__":
    proxy = serve(os.environ["CLAUDE_CODE_OAUTH_TOKEN"])
    with open(sys.argv[1] + ".tmp", "w") as file:
        file.write(str(proxy.server_port))
    os.rename(sys.argv[1] + ".tmp", sys.argv[1])
    proxy.serve_forever()
