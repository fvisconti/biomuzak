import React from 'react';
import { Button, Center, Text, VStack } from '@chakra-ui/react';

// Catches chunk-load failures (e.g. a stale index.html after a redeploy) and
// offers recovery instead of a blank page.
class ErrorBoundary extends React.Component {
    constructor(props) {
        super(props);
        this.state = { hasError: false };
    }

    static getDerivedStateFromError() {
        return { hasError: true };
    }

    render() {
        if (this.state.hasError) {
            return (
                <Center h="100vh">
                    <VStack spacing={4}>
                        <Text>The app failed to load a new version.</Text>
                        <Button colorScheme="brand" onClick={() => window.location.reload()}>
                            Reload
                        </Button>
                    </VStack>
                </Center>
            );
        }
        return this.props.children;
    }
}

export default ErrorBoundary;
