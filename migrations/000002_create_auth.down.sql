DROP TRIGGER users_invalidate_auth ON users;
DROP FUNCTION invalidate_user_auth();
DROP TABLE auth_flows, auth_factors, auth_accounts, auth_actions, auth_sessions, auth_credentials;
