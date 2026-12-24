import React, { Suspense, lazy } from 'react';
import { BrowserRouter as Router, Routes, Route, Navigate } from 'react-router-dom';
import { Spinner, Center } from '@chakra-ui/react';
import MainLayout from './components/Layout/MainLayout';
import ErrorBoundary from './components/ErrorBoundary';

// Route-level code splitting: pages load on navigation instead of all in one
// 793 KB chunk before first paint.
const Login = lazy(() => import('./pages/Login'));
const Register = lazy(() => import('./pages/Register'));
const Upload = lazy(() => import('./pages/Upload'));
const Playlists = lazy(() => import('./pages/Playlists'));
const PlaylistDetails = lazy(() => import('./pages/PlaylistDetails'));
const Library = lazy(() => import('./pages/Library'));
const Tidal = lazy(() => import('./pages/Tidal'));
const AdminUsers = lazy(() => import('./pages/AdminUsers'));
import { AuthProvider, useAuth } from './context/AuthContext';
import { PlayerProvider } from './context/PlayerContext';
import { DragProvider } from './context/DragContext';
import { PlaylistProvider } from './context/PlaylistContext';

// Protected Route Component
const ProtectedRoute = ({ children }) => {
  const { token, loading } = useAuth();

  if (loading) {
    return null;
  }

  if (!token) {
    return <Navigate to="/login" replace />;
  }

  return children;
};

const App = () => {
  return (
    <AuthProvider>
      <PlaylistProvider>
        <PlayerProvider>
          <DragProvider>
            <Router>
              <ErrorBoundary>
              <Suspense fallback={<Center h="100vh"><Spinner size="xl" /></Center>}>
              <Routes>
                <Route path="/login" element={<Login />} />
                <Route path="/register" element={<Register />} />

                <Route path="/" element={
                  <ProtectedRoute>
                    <MainLayout>
                      <Navigate to="/library" replace />
                    </MainLayout>
                  </ProtectedRoute>
                } />

                <Route path="/upload" element={
                  <ProtectedRoute>
                    <MainLayout>
                      <Upload />
                    </MainLayout>
                  </ProtectedRoute>
                } />

                <Route path="/playlists" element={
                  <ProtectedRoute>
                    <MainLayout>
                      <Playlists />
                    </MainLayout>
                  </ProtectedRoute>
                } />

                <Route path="/playlists/:playlistID" element={
                  <ProtectedRoute>
                    <MainLayout>
                      <PlaylistDetails />
                    </MainLayout>
                  </ProtectedRoute>
                } />

                <Route path="/library" element={
                  <ProtectedRoute>
                    <MainLayout>
                      <Library />
                    </MainLayout>
                  </ProtectedRoute>
                } />

                <Route path="/tidal" element={
                  <ProtectedRoute>
                    <MainLayout>
                      <Tidal />
                    </MainLayout>
                  </ProtectedRoute>
                } />
                <Route path="/admin/users" element={
                  <ProtectedRoute>
                    <MainLayout>
                      <AdminUsers />
                    </MainLayout>
                  </ProtectedRoute>
                } />
              </Routes>
              </Suspense>
              </ErrorBoundary>
            </Router>
          </DragProvider>
        </PlayerProvider>
      </PlaylistProvider>
    </AuthProvider>
  );
};

export default App;
