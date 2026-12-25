import React, { useState } from 'react';
import { Lock, Navigation } from 'lucide-react';
import { api } from '../api';

interface Props {
  onSuccess: (user: string) => void;
}

export const LoginView: React.FC<Props> = ({ onSuccess }) => {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!username.trim() || !password) {
      setError('아이디와 비밀번호를 입력하세요.');
      return;
    }
    setLoading(true);
    setError('');
    try {
      const res = await api.login(username.trim(), password);
      onSuccess(res.user);
    } catch (err) {
      setError(err instanceof Error ? err.message : '로그인 실패');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="login-page">
      <form className="login-card" onSubmit={handleSubmit}>
        <div className="login-header">
          <div className="login-icon">
            <Navigation size={20} />
          </div>
          <div>
            <h2>OwnTrack Lite</h2>
            <p>위치 · Wi-Fi 타임라인 로그인</p>
          </div>
        </div>

        <div className="field" style={{ marginBottom: 10 }}>
          <label>아이디</label>
          <input
            className="input"
            type="text"
            autoComplete="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            placeholder="admin"
            autoFocus
          />
        </div>

        <div className="field" style={{ marginBottom: 14 }}>
          <label>비밀번호</label>
          <input
            className="input"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder="••••••••"
          />
        </div>

        {error && <div className="login-error">{error}</div>}

        <button className="btn primary login-submit" type="submit" disabled={loading}>
          <Lock size={14} />
          {loading ? '확인 중...' : '로그인'}
        </button>
      </form>
    </div>
  );
};
