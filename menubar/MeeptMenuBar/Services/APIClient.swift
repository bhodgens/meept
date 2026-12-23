//
//  APIClient.swift
//  MeeptMenuBar
//

import Foundation

class APIClient {
    private let baseURL: URL
    private let apiToken: String?
    private let session: URLSession

    init(baseURL: String = "https://localhost:8081", apiToken: String? = nil) {
        // Fall back to the canonical localhost URL if the configured value
        // is malformed — matches ConfigService/DashboardService behavior and
        // avoids a force-unwrap crash on user-controlled menubar.json5 input.
        if let url = URL(string: baseURL) {
            self.baseURL = url
        } else {
            self.baseURL = URL(string: "https://localhost:8081")!
        }
        self.apiToken = apiToken

        // Accept self-signed certs for localhost — matches the Go server's
        // auto-generated cert. TODO: pin the exact cert fingerprint.
        let config = URLSessionConfiguration.ephemeral
        config.tlsMinimumSupportedProtocolVersion = .TLSv12
        self.session = URLSession(
            configuration: config,
            delegate: LocalhostTrustDelegate.shared,
            delegateQueue: nil
        )
    }

    // MARK: - Health Check (no auth required)

    func checkHealth() async throws -> Bool {
        let request = try makeRequest(path: "/health", method: "GET", requiresAuth: false)
        let (_, response) = try await session.data(for: request)
        guard let httpResponse = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        return (200..<300).contains(httpResponse.statusCode)
    }

    // MARK: - Daemon Status (async/await)

    func getDaemonStatus() async throws -> DaemonStatus {
        let request = try makeRequest(path: "/api/v1/daemon/status", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        let status = try decoder.decode(DaemonStatusResponse.self, from: data)
        return DaemonStatus(
            running: status.running,
            pid: status.pid,
            uptime: status.uptime,
            state: DaemonState(rawValue: status.state) ?? .offline
        )
    }

    func restartDaemon() async throws {
        let request = try makeRequest(path: "/api/v1/daemon/restart", method: "POST")
        try await performVoid(request: request)
    }

    // MARK: - MCP Servers (async/await)

    /// Fetches the full list of configured MCP servers with runtime stats.
    func getMCPServers() async throws -> [MCPServer] {
        let request = try makeRequest(path: "/api/v1/mcp/servers", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        let resp = try decoder.decode(MCPServersResponse.self, from: data)
        return resp.servers.map { MCPServer(from: $0) }
    }

    /// Toggles a single MCP server's `enabled` flag. Persists on the daemon
    /// side (atomic write to `mcp_servers.json5` + manager reload) and returns
    /// the updated entry.
    func setMCPEnabled(name: String, enabled: Bool) async throws -> MCPServer {
        var request = try makeRequest(path: "/api/v1/mcp/servers/\(name)/enabled", method: "PUT")
        let body = try JSONEncoder().encode(["enabled": enabled])
        request.httpBody = body
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        let status = try decoder.decode(MCPServerStatus.self, from: data)
        return MCPServer(from: status)
    }

    // MARK: - Session Designation (async/await)

    /// Fetches sessions that are designated (waiting for human input, etc.).
    func getDesignatedSessions() async throws -> DesignatedSessionsResponse {
        let request = try makeRequest(path: "/api/v1/sessions/designated", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        return try decoder.decode(DesignatedSessionsResponse.self, from: data)
    }

    /// Acknowledges a designated session, clearing its designation.
    func acknowledgeSession(_ sessionID: String) async throws {
        let request = try makeRequest(
            path: "/api/v1/sessions/designated/\(sessionID)",
            method: "PUT"
        )
        try await performVoid(request: request)
    }

    // MARK: - Epistemic Memory (async/await)

    func getReviewQueue() async throws -> ReviewQueue {
        let request = try makeRequest(path: "/api/v1/memory/review-queue", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        return try decoder.decode(ReviewQueue.self, from: data)
    }

    func promoteClaim(id: String) async throws {
        let request = try makeRequest(path: "/api/v1/memory/claims/\(id)/promote", method: "POST")
        try await performVoid(request: request)
    }

    func rejectClaim(id: String) async throws {
        let request = try makeRequest(path: "/api/v1/memory/claims/\(id)/reject", method: "POST")
        try await performVoid(request: request)
    }

    // MARK: - Reasoning Configuration (async/await)

    /// Fetches the supported reasoning effort tiers and their default budgets.
    /// Backed by `GET /api/v1/reasoning/tiers` (RPC: `reasoning.list_tiers`).
    func getReasoningTiers() async throws -> Data {
        let request = try makeRequest(path: "/api/v1/reasoning/tiers", method: "GET")
        return try await performData(request: request)
    }

    /// Fetches the global per-tier token budgets.
    /// Backed by `GET /api/v1/reasoning/budgets` (RPC: `reasoning.get_budgets`).
    func getReasoningBudgets() async throws -> Data {
        let request = try makeRequest(path: "/api/v1/reasoning/budgets", method: "GET")
        return try await performData(request: request)
    }

    /// Updates the global per-tier token budgets. Passes the body through to
    /// `POST /api/v1/reasoning/budgets` (RPC: `reasoning.set_budgets`).
    /// Returns the resulting decoded budgets payload for UI refresh.
    func setReasoningBudgets(_ budgets: [String: Int]) async throws -> Data {
        var request = try makeRequest(path: "/api/v1/reasoning/budgets", method: "POST")
        request.httpBody = try JSONEncoder().encode(budgets)
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        return try await performData(request: request)
    }

    /// Fetches per-agent reasoning configuration. Backed by
    /// `GET /api/v1/reasoning/agents` (RPC: `reasoning.list_agents`).
    /// Note: the response is a single-agent payload when filtered, or an
    /// array envelope otherwise. The caller decodes per-shape.
    func getReasoningAgents() async throws -> Data {
        let request = try makeRequest(path: "/api/v1/reasoning/agents", method: "GET")
        return try await performData(request: request)
    }

    // MARK: - Agents / Employees (async/await)

    /// Lists the unified agent population. Backed by
    /// `GET /api/v1/agents/roster` (RPC: `agents.roster`) — registry agents +
    /// bots + employees, the same rows TUI/GUI show (leaf 04, contract C4).
    /// Previously `GET /api/v1/agents` (employees only), which hid voice-bound
    /// employees and every registry agent from this surface (defect B).
    func listAgents() async throws -> [Employee] {
        let request = try makeRequest(path: "/api/v1/agents/roster", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        let resp = try decoder.decode(RosterListResponse.self, from: data)
        return resp.agents.map { Employee(from: $0) }
    }

    /// Pauses the given employee. Backed by `POST /api/v1/agents/{id}/pause`.
    func pauseAgent(id: String) async throws {
        let request = try makeRequest(path: "/api/v1/agents/\(id)/pause", method: "POST")
        try await performVoid(request: request)
    }

    /// Resumes the given employee. Backed by `POST /api/v1/agents/{id}/resume`.
    func resumeAgent(id: String) async throws {
        let request = try makeRequest(path: "/api/v1/agents/\(id)/resume", method: "POST")
        try await performVoid(request: request)
    }

    /// Triggers a single invocation of the given employee. Backed by
    /// `POST /api/v1/agents/{id}/trigger`.
    func triggerAgent(id: String) async throws {
        let request = try makeRequest(path: "/api/v1/agents/\(id)/trigger", method: "POST")
        try await performVoid(request: request)
    }

    /// Fetches a single employee by ID. Backed by `GET /api/v1/agents/{id}`.
    func getAgent(id: String) async throws -> Employee {
        let request = try makeRequest(path: "/api/v1/agents/\(id)", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        let wire = try decoder.decode(EmployeeWire.self, from: data)
        return Employee(from: wire)
    }

    /// Fetches goals for an employee. Backed by `GET /api/v1/agents/{id}/goals`.
    func listGoals(employeeID: String) async throws -> [Goal] {
        let request = try makeRequest(path: "/api/v1/agents/\(employeeID)/goals", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        let resp = try decoder.decode(GoalListResponse.self, from: data)
        return resp.goals.map { Goal(from: $0) }
    }

    /// Fetches the audit findings count for one employee over the daemon's
    /// window. Backed by `GET /api/v1/agents/{id}/audit/findings-count`
    /// (RPC: `agents.findings.count`; issue #310). The roster list no longer
    /// carries `findings_count` (#243 wire-omitted, always zero), so this is
    /// fetched lazily when the detail sheet opens — never per poll.
    /// Optional `since` is left unset to use the server's 168h default.
    func findingsCount(id: String, since: String? = nil) async throws -> Int {
        var path = "/api/v1/agents/\(id)/audit/findings-count"
        if let since, !since.isEmpty {
            var comps = URLComponents(string: path)!
            comps.queryItems = [URLQueryItem(name: "since", value: since)]
            path = comps.string ?? path
        }
        let request = try makeRequest(path: path, method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        let resp = try decoder.decode(FindingsCountResponse.self, from: data)
        return resp.count ?? 0
    }

    /// Approves a pending plan. Backed by
    /// `POST /api/v1/plans/{pid}/approve` with body {approver_id, employee_id}.
    /// S6: migrated from the deprecated agent-scoped endpoint.
    func approvePlan(employeeID: String, goalID: String, planID: String) async throws {
        let path = "/api/v1/plans/\(planID)/approve"
        var request = try makeRequest(path: path, method: "POST")
        let body = try JSONEncoder().encode([
            "approver_id": employeeID,
            "employee_id": employeeID
        ])
        request.httpBody = body
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        try await performVoid(request: request)
    }

    /// Rejects a pending plan. Backed by
    /// `POST /api/v1/plans/{pid}/reject` with body {by, reason}.
    /// S6: migrated from the deprecated agent-scoped endpoint.
    func rejectPlan(employeeID: String, goalID: String, planID: String, reason: String) async throws {
        let path = "/api/v1/plans/\(planID)/reject"
        var request = try makeRequest(path: path, method: "POST")
        let body = try JSONEncoder().encode([
            "by": employeeID,
            "reason": reason
        ])
        request.httpBody = body
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        try await performVoid(request: request)
    }

    // MARK: - Backward-compatible completion handler wrappers

    func getDaemonStatus(completion: @escaping (Result<DaemonStatus, Error>) -> Void) {
        Task {
            do {
                let status = try await getDaemonStatus()
                completion(.success(status))
            } catch {
                completion(.failure(error))
            }
        }
    }

    func restartDaemon(completion: @escaping (Result<Void, Error>) -> Void) {
        Task {
            do {
                try await restartDaemon()
                completion(.success(()))
            } catch {
                completion(.failure(error))
            }
        }
    }

    func getMCPServers(completion: @escaping (Result<[MCPServer], Error>) -> Void) {
        Task {
            do {
                let servers = try await getMCPServers()
                completion(.success(servers))
            } catch {
                completion(.failure(error))
            }
        }
    }

    func setMCPEnabled(
        name: String, enabled: Bool,
        completion: @escaping (Result<MCPServer, Error>) -> Void
    ) {
        Task {
            do {
                let server = try await setMCPEnabled(name: name, enabled: enabled)
                completion(.success(server))
            } catch {
                completion(.failure(error))
            }
        }
    }

    // MARK: - Eval Runs (async/await)

    /// Fetches recent eval runs. Backed by `GET /api/v1/eval/runs`.
    func listEvalRuns() async throws -> EvalRunsResponse {
        let request = try makeRequest(path: "/api/v1/eval/runs", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        return try decoder.decode(EvalRunsResponse.self, from: data)
    }

    // MARK: - Memory Facts (async/await)

    /// Fetches active memory facts. Backed by `GET /api/v1/memory/facts`.
    func listMemoryFacts() async throws -> MemoryFactsResponse {
        let request = try makeRequest(path: "/api/v1/memory/facts", method: "GET")
        let data = try await performData(request: request)
        let decoder = JSONDecoder()
        return try decoder.decode(MemoryFactsResponse.self, from: data)
    }

    // MARK: - Private helpers

    private func makeRequest(path: String, method: String, requiresAuth: Bool = true) throws -> URLRequest {
        let url = baseURL.appendingPathComponent(path)
        var request = URLRequest(url: url)
        request.httpMethod = method
        if requiresAuth {
            guard let token = apiToken, !token.isEmpty else {
                throw APIError.noAPITokenConfigured
            }
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        return request
    }

    private func performData(request: URLRequest) async throws -> Data {
        let (data, response) = try await session.data(for: request)
        guard let httpResponse = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        guard (200..<300).contains(httpResponse.statusCode) else {
            let body = extractErrorMessage(from: data)
            throw APIError.httpError(httpResponse.statusCode, body)
        }
        guard !data.isEmpty else {
            throw APIError.invalidResponse
        }
        return data
    }

    private func perform<T>(
        request: URLRequest,
        parse: (Data) throws -> T
    ) async throws -> T {
        let data = try await performData(request: request)
        do {
            return try parse(data)
        } catch let error as APIError {
            throw error
        } catch {
            throw APIError.decodingError(error.localizedDescription)
        }
    }

    private func performVoid(request: URLRequest) async throws {
        let (data, response) = try await session.data(for: request)
        guard let httpResponse = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        guard (200..<300).contains(httpResponse.statusCode) else {
            let body = extractErrorMessage(from: data)
            throw APIError.httpError(httpResponse.statusCode, body)
        }
    }

    private func extractErrorMessage(from data: Data?) -> String? {
        guard let data = data else { return nil }
        if let json = try? JSONSerialization.jsonObject(with: data) as? [String: String] {
            return json["message"] ?? json["error"]
        }
        return String(data: data, encoding: .utf8)
    }
}

// MARK: - URLSessionDelegate for self-signed localhost certs

class LocalhostTrustDelegate: NSObject, URLSessionDelegate, @unchecked Sendable {
    static let shared = LocalhostTrustDelegate()

    func urlSession(
        _ session: URLSession,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        guard let serverTrust = challenge.protectionSpace.serverTrust,
              let host = challenge.protectionSpace.host as String? else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        // Only accept self-signed certs for localhost
        if host == "localhost" || host == "127.0.0.1" || host == "::1" {
            let credential = URLCredential(trust: serverTrust)
            completionHandler(.useCredential, credential)
        } else {
            completionHandler(.performDefaultHandling, nil)
        }
    }
}

// MARK: - Data models

struct DaemonStatusResponse: Codable {
    let running: Bool
    let pid: Int
    let uptime: String
    let state: String
}

struct MemoryFactsResponse: Codable {
    let facts: [MemoryFact]
    let count: Int
}

struct MemoryFact: Codable {
    let key: String
    let value: String
    let kind: String
    let updated_at: String
}

struct EvalRunsResponse: Codable {
    let runs: [EvalRun]
}

struct EvalRun: Codable {
    let id: String
    let kind: String
    let task_id: String
    let harness_hash: String
    let outcomes: [EvalOutcome]
}

struct EvalOutcome: Codable {
    let passed: Bool
}

enum APIError: LocalizedError {
    case invalidURL
    case invalidResponse
    case httpError(Int, String?)
    case networkError(String)
    case decodingError(String)
    case noAPITokenConfigured

    var errorDescription: String? {
        switch self {
        case .invalidURL:
            return "invalid URL"
        case .invalidResponse:
            return "invalid response from server"
        case .httpError(let code, let message):
            switch code {
            case 401:
                return "missing API token — add api_token to ~/.meept/menubar.json5"
            case 418:
                return "invalid API token (HTTP 418)"
            case 426:
                return "use HTTPS for this endpoint (HTTP 426)"
            default:
                if let msg = message {
                    return "server error \(code): \(msg)"
                }
                return "server error: \(code)"
            }
        case .networkError(let msg):
            return "network error: \(msg)"
        case .decodingError(let msg):
            return "failed to decode response: \(msg)"
        case .noAPITokenConfigured:
            return "no API token configured — run 'meept token generate --save' or add api_token to ~/.meept/menubar.json5"
        }
    }
}
