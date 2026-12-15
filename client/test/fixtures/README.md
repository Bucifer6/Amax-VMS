`test.crt` and `test.key` are a throwaway self-signed certificate used only by the client tests to check certificate pinning. They protect nothing.

`api/` holds answers and live events recorded from a real server set up from scratch for a test (two simulated cameras, made-up people and alarms), for `api_contract_test.dart`. Sign-in tokens and integration and access system tokens were left out. The `.disposition` files hold the `Content-Disposition` header the server sent with each download.
