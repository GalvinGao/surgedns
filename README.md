# surgedns

A tool that queries DNS records (A and AAAA) for hostnames extracted from a Surge server configuration file and writes the results to a hosts file for copy-pasting into the `[Host]` section of your Surge configuration.

## Usage

1. Copy *ONLY* your Surge server configuration (`[Proxy]` section, excluding `[Proxy]` section header) to `servers.txt`. Example:

```
Server Name = ss, hostname.example.com, port, ...
```

2. Run the program:

   ```bash
   go run main.go
   ```

   Or specify custom input/output files:

   ```bash
   go run main.go -i /path/to/servers.txt -o /path/to/hosts.txt
   ```

3. Results will be written to `hosts.txt` (or the file specified with `-o`)

## License

MIT
