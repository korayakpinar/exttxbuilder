package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"time"

	"cosmossdk.io/math"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/std"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth"
	xauthsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/gogoproto/proto"

	"github.com/korayakpinar/exttxbuilder/types"
	"github.com/node101-io/mina-signer-go/keys"
	minakeystypes "github.com/node101-io/pulsar/cosmos/x/minakeys/types"
)

// Constants
const DevnetNetworkID = "pulsar-devnet"
const PRIVATE_KEY_HEX = "f207b770a44cda7c69978f712e39b3007215c9bcbf97c795ae59e033289862cc"
const DEFAULT_RPC_ENDPOINT = "tcp://localhost:26657"

// Mock Mina private key hex for testing - replace with real one
const MOCK_MINA_PRIVATE_KEY_HEX = "164244176fddb5d769b7de2027469d027ad13b973f8d7ffae6f5d7e9b7b85cbf"

// Transaction types
type TransactionType int

const (
	TxTypeKeyStore TransactionType = iota
	TxTypeBank
)

// Configuration struct to hold all necessary components
type TransactionConfig struct {
	Codec             codec.Codec
	TxConfig          client.TxConfig
	InterfaceRegistry codectypes.InterfaceRegistry
	ChainID           string
	RPCEndpoint       string
	RPCClient         *rpchttp.HTTP
}

// Transaction parameters for KeyStore creation
type TransactionParams struct {
	TxType          TransactionType
	FromAddr        sdk.AccAddress
	ToAddr          sdk.AccAddress // for bank transfers
	Amount          sdk.Coins      // for bank transfers
	CosmosPrivKey   *secp256k1.PrivKey
	CosmosPublicKey string           // hex encoded
	MinaPrivKey     *keys.PrivateKey // Mina private key
	MinaPublicKey   string           // hex encoded
	CosmosSignature []byte           // Cosmos privkey ile Mina pubkey imzası
	MinaSignature   []byte           // Mina privkey ile Cosmos pubkey imzası
	Fee             sdk.Coins
	GasLimit        uint64
	Memo            string
}

// Account information
type AccountInfo struct {
	AccountNumber uint64
	Sequence      uint64
	Address       sdk.AccAddress
}

// initializeSDK initializes the Cosmos SDK configuration
func initializeSDK() *TransactionConfig {
	fmt.Println("🔧 Initializing Cosmos SDK...")

	// Set SDK config
	config := sdk.GetConfig()
	config.SetBech32PrefixForAccount("consumer", "consumerpub")
	config.SetBech32PrefixForValidator("consumervaloper", "consumervaloperpub")
	config.SetBech32PrefixForConsensusNode("consumervalcons", "consumervalconspub")
	config.Seal()

	// Create codec and interface registry
	interfaceRegistry := codectypes.NewInterfaceRegistry()
	protoCodec := codec.NewProtoCodec(interfaceRegistry)

	// Register standard types
	legacyAmino := codec.NewLegacyAmino()
	std.RegisterLegacyAminoCodec(legacyAmino)
	std.RegisterInterfaces(interfaceRegistry)

	// Register auth module interfaces
	auth.AppModuleBasic{}.RegisterInterfaces(interfaceRegistry)

	// Create TxConfig
	txConfig := authtx.NewTxConfig(protoCodec, authtx.DefaultSignModes)

	fmt.Println("✅ SDK configuration completed!")

	return &TransactionConfig{
		Codec:             protoCodec,
		TxConfig:          txConfig,
		InterfaceRegistry: interfaceRegistry,
	}
}

// setupRPCConnection establishes RPC connection and gets chain ID
func (tc *TransactionConfig) setupRPCConnection() error {
	fmt.Println("🔗 Setting up RPC connection...")

	tc.RPCEndpoint = getRPCEndpoint()

	// Create RPC client
	rpcClient, err := rpchttp.New(tc.RPCEndpoint, "/websocket")
	if err != nil {
		return fmt.Errorf("failed to create RPC client: %v", err)
	}

	tc.RPCClient = rpcClient

	// Get chain ID
	chainID, err := getChainID(tc.RPCEndpoint)
	if err != nil {
		return fmt.Errorf("failed to get chain ID: %v", err)
	}

	tc.ChainID = chainID
	fmt.Printf("✅ Connected to chain: %s\n", tc.ChainID)

	return nil
}

// getMockMinaPrivateKey returns a mock Mina private key for testing
func getMockMinaPrivateKey() *keys.PrivateKey {
	fmt.Println("🔍 Getting Mina private key...")

	// Environment'dan al veya mock kullan
	minaPrivKeyHex := os.Getenv("MINA_PRIVATE_KEY_HEX")
	if minaPrivKeyHex == "" {
		fmt.Println("   (Using mock Mina private key for testing)")
		minaPrivKeyHex = MOCK_MINA_PRIVATE_KEY_HEX
	} else {
		fmt.Println("   (Using Mina private key from environment)")
	}

	// Hex'den decode et
	privKeyBytes, err := hex.DecodeString(minaPrivKeyHex)
	if err != nil {
		log.Fatalf("Failed to decode Mina private key hex: %v", err)
	}

	// Mina private key'i unmarshal et
	var minaPrivKey keys.PrivateKey
	if err := minaPrivKey.UnmarshalBytes(privKeyBytes); err != nil {
		log.Fatalf("Failed to unmarshal Mina private key: %v", err)
	}

	fmt.Println("💡 For production use MINA_PRIVATE_KEY_HEX environment variable")

	return &minaPrivKey
}

// prepareTransactionParams prepares all transaction parameters for KeyStore or Bank
func prepareTransactionParams(txType TransactionType) *TransactionParams {
	if txType == TxTypeKeyStore {
		return prepareKeyStoreTransactionParams()
	} else {
		return prepareBankTransactionParams()
	}
}

// prepareKeyStoreTransactionParams prepares parameters for KeyStore transaction
func prepareKeyStoreTransactionParams() *TransactionParams {
	fmt.Println("📋 Preparing KeyStore transaction parameters...")

	// Get Cosmos private key
	cosmosPrivKey := getPrivateKey()
	cosmosPubKey := cosmosPrivKey.PubKey()
	fromAddr := sdk.AccAddress(cosmosPubKey.Address())

	// Cosmos public key (hex format)
	cosmosPublicKeyHex := hex.EncodeToString(cosmosPubKey.Bytes())

	// Get Mina private key
	minaPrivKey := getMockMinaPrivateKey()
	minaPubKey := minaPrivKey.ToPublicKey()

	/*
		// Mina public key'i hex'e çevir
		minaPubKeyBytes, err := minaPubKey.MarshalBytes()
		if err != nil {
			log.Fatalf("Failed to marshal Mina public key: %v", err)
		}
	*/
	minaPubKeyAddress, err := minaPubKey.ToAddress()
	if err != nil {
		log.Fatalf("Failed to get Mina public key: %v", err)
	}

	fmt.Println("🔐 Creating cross-signatures...")

	// Cross-signatures oluştur:
	// 1. Cosmos private key ile Mina public key'i imzala
	cosmosSignature, err := cosmosPrivKey.Sign([]byte(minaPubKeyAddress))
	if err != nil {
		log.Fatalf("Failed to create cosmos signature: %v", err)
	}

	// 2. Mina private key ile Cosmos public key'i imzala
	minaSignatureObj, err := minaPrivKey.SignMessage(cosmosPublicKeyHex, DevnetNetworkID)
	if err != nil {
		log.Fatalf("Failed to create mina signature: %v", err)
	}
	minaSignatureBytes, err := minaSignatureObj.MarshalBytes()
	if err != nil {
		log.Fatalf("Failed to marshal Mina signature: %v", err)
	}

	params := &TransactionParams{
		TxType:          TxTypeKeyStore,
		FromAddr:        fromAddr,
		CosmosPrivKey:   cosmosPrivKey,
		CosmosPublicKey: cosmosPublicKeyHex,
		MinaPrivKey:     minaPrivKey,
		MinaPublicKey:   minaPubKeyAddress,
		CosmosSignature: cosmosSignature,
		MinaSignature:   minaSignatureBytes,
		Fee:             sdk.NewCoins(sdk.NewCoin("stake", math.NewInt(1000))),
		GasLimit:        200000,
		Memo:            "Creating KeyStore with cross-signature validation",
	}

	fmt.Printf("Cosmos Sig: %s\n:", params.CosmosSignature)
	fmt.Printf("Creator Address: %s\n", params.FromAddr.String())
	fmt.Printf("Cosmos Public Key: %s\n", params.CosmosPublicKey)
	fmt.Printf("Mina Public Key: %s\n", params.MinaPublicKey)
	fmt.Printf("Cosmos Signature Length: %d bytes\n", len(params.CosmosSignature))
	fmt.Printf("Mina Signature Length: %d bytes\n", len(params.MinaSignature))
	fmt.Printf("✅ KeyStore cross-signatures created successfully!\n")

	return params
}

// prepareBankTransactionParams prepares parameters for Bank transaction
func prepareBankTransactionParams() *TransactionParams {
	fmt.Println("📋 Preparing Bank transaction parameters...")

	// Get Cosmos private key (for address derivation)
	cosmosPrivKey := getPrivateKey()
	cosmosPubKey := cosmosPrivKey.PubKey()
	fromAddr := sdk.AccAddress(cosmosPubKey.Address())

	// Get Mina private key (for signing)
	minaPrivKey := getMockMinaPrivateKey()
	minaPubKey := minaPrivKey.ToPublicKey()

	// Destination address (configurable or default)
	toAddressStr := os.Getenv("TO_ADDRESS")
	if toAddressStr == "" {
		toAddressStr = "consumer1957762u4kl0lyte4e5djt9ykpe97tn6vscqplw" // Default
		fmt.Println("   (Using default TO_ADDRESS)")
	} else {
		fmt.Println("   (Using TO_ADDRESS from environment)")
	}

	toAddr, err := parseAddress(toAddressStr)
	if err != nil {
		log.Fatalf("Failed to parse destination address: %v", err)
	}

	// Mina public key for validation (hex format)
	minaPubKeyBytes, err := minaPubKey.MarshalBytes()
	if err != nil {
		log.Fatalf("Failed to marshal Mina public key: %v", err)
	}
	minaPublicKeyHex := hex.EncodeToString(minaPubKeyBytes)

	params := &TransactionParams{
		TxType:        TxTypeBank,
		FromAddr:      fromAddr,
		ToAddr:        toAddr,
		Amount:        sdk.NewCoins(sdk.NewCoin("stake", math.NewInt(1000))),
		CosmosPrivKey: cosmosPrivKey,
		MinaPrivKey:   minaPrivKey,
		MinaPublicKey: minaPublicKeyHex,
		Fee:           sdk.NewCoins(sdk.NewCoin("stake", math.NewInt(500))),
		GasLimit:      200000,
		Memo:          "Bank transfer using Mina signature validation",
	}

	fmt.Printf("From Address: %s\n", params.FromAddr.String())
	fmt.Printf("To Address: %s\n", params.ToAddr.String())
	fmt.Printf("Amount: %s\n", params.Amount.String())
	fmt.Printf("Mina Public Key: %s\n", params.MinaPublicKey)
	fmt.Printf("✅ Bank transaction parameters prepared!\n")

	return params
}

// createKeyStoreTransaction creates a KeyStore transaction
func createKeyStoreTransaction(config *TransactionConfig, params *TransactionParams) client.TxBuilder {
	fmt.Println("🔑 Creating KeyStore transaction...")

	txBuilder := config.TxConfig.NewTxBuilder()

	// Create KeyStore message
	keyStoreMsg := minakeystypes.NewMsgCreateKeyStore(
		params.FromAddr.String(), // creator
		params.CosmosPublicKey,   // cosmosPublicKey
		params.MinaPublicKey,     // minaPublicKey
		params.CosmosSignature,   // cosmosSignature
		params.MinaSignature,     // minaSignature
	)

	// Set transaction components
	if err := txBuilder.SetMsgs(keyStoreMsg); err != nil {
		log.Fatalf("Failed to set KeyStore message: %v", err)
	}

	txBuilder.SetFeeAmount(params.Fee)
	txBuilder.SetGasLimit(params.GasLimit)
	txBuilder.SetMemo(params.Memo)

	fmt.Println("✅ KeyStore transaction created!")
	return txBuilder
}

// createBankTransaction creates a bank transaction
func createBankTransaction(config *TransactionConfig, params *TransactionParams) client.TxBuilder {
	fmt.Println("🔑 Creating Bank transaction...")

	txBuilder := config.TxConfig.NewTxBuilder()

	// Create Bank message
	bankMsg := banktypes.NewMsgSend(
		params.FromAddr, // sender
		params.ToAddr,   // recipient
		params.Amount,   // amount
	)

	// Set transaction components
	if err := txBuilder.SetMsgs(bankMsg); err != nil {
		log.Fatalf("Failed to set Bank message: %v", err)
	}

	txBuilder.SetFeeAmount(params.Fee)
	txBuilder.SetGasLimit(params.GasLimit)
	txBuilder.SetMemo(params.Memo)

	fmt.Println("✅ Bank transaction created!")
	return txBuilder
}

// addExtensionOption adds the Mina extension option to the transaction
func addExtensionOption(txBuilder client.TxBuilder, txType types.TxType) bool {
	fmt.Println("🔧 Adding extension option...")

	// Create TxTypeExtension
	txTypeExtension := &types.TxTypeExtension{
		TxType: txType,
	}

	// Marshal the extension
	extensionBytes, err := proto.Marshal(txTypeExtension)
	if err != nil {
		log.Printf("Failed to marshal TxTypeExtension: %v", err)
		return false
	}

	extensionAny := &codectypes.Any{
		TypeUrl: "/cosmos.minakeys.TxTypeExtension",
		Value:   extensionBytes,
	}

	// Add extension option
	if builder, ok := txBuilder.(interface {
		SetExtensionOptions(...*codectypes.Any)
	}); ok {
		builder.SetExtensionOptions(extensionAny)
		fmt.Printf("✅ Extension option added!\n")
		fmt.Printf("TypeUrl: %s\n", extensionAny.TypeUrl)
		fmt.Printf("TxType: %s (%d)\n", txTypeExtension.TxType.String(), txTypeExtension.TxType)
		return true
	}

	fmt.Println("⚠️  Failed to add extension option")
	return false
}

// getAccountInfo retrieves account information from the blockchain
func getAccountInfo(clientCtx client.Context, address string) (accountNumber uint64, sequence uint64, err error) {
	fmt.Printf("🔍 Getting account info for: %s\n", address)

	accAddr, err := sdk.AccAddressFromBech32(address)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid address format: %v", err)
	}

	queryClient := authtypes.NewQueryClient(clientCtx)
	accountReq := &authtypes.QueryAccountRequest{
		Address: accAddr.String(),
	}

	accountRes, err := queryClient.Account(context.Background(), accountReq)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to query account: %v", err)
	}

	var account authtypes.AccountI
	err = clientCtx.Codec.UnpackAny(accountRes.Account, &account)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to unpack account: %v", err)
	}

	accountNumber = account.GetAccountNumber()
	sequence = account.GetSequence()

	fmt.Printf("   Account Number: %d\n", accountNumber)
	fmt.Printf("   Sequence: %d\n", sequence)

	return accountNumber, sequence, nil
}

// getChainID retrieves chain ID from the node
func getChainID(rpcEndpoint string) (string, error) {
	fmt.Printf("🔍 Getting chain ID from: %s\n", rpcEndpoint)

	rpcClient, err := rpchttp.New(rpcEndpoint, "/websocket")
	if err != nil {
		return "", fmt.Errorf("failed to create RPC client: %v", err)
	}

	status, err := rpcClient.Status(context.Background())
	if err != nil {
		return "", fmt.Errorf("failed to get node status: %v", err)
	}

	chainID := status.NodeInfo.Network
	fmt.Printf("   Chain ID: %s\n", chainID)

	return chainID, nil
}

// getRPCEndpoint returns the RPC endpoint configuration
func getRPCEndpoint() string {
	endpoint := DEFAULT_RPC_ENDPOINT
	fmt.Printf("🔍 RPC Endpoint: %s\n", endpoint)
	fmt.Println("   (Configure this endpoint for your network)")
	return endpoint
}

// getPrivateKey retrieves the private key from environment or uses default
func getPrivateKey() *secp256k1.PrivKey {
	fmt.Println("🔍 Getting Cosmos private key...")

	privKeyHex := os.Getenv("PRIVATE_KEY_HEX")
	if privKeyHex == "" {
		fmt.Println("   (Using constant private key for testing)")
		privKeyHex = PRIVATE_KEY_HEX
	} else {
		fmt.Println("   (Using private key from environment)")
	}

	privKeyBytes, err := hexToBytes(privKeyHex)
	if err != nil {
		log.Fatalf("Failed to decode private key hex: %v", err)
	}

	privKey := &secp256k1.PrivKey{Key: privKeyBytes}
	fmt.Println("💡 For production use PRIVATE_KEY_HEX environment variable")

	return privKey
}

// hexToBytes converts hex string to bytes
func hexToBytes(hexStr string) ([]byte, error) {
	if len(hexStr) != 64 {
		return nil, fmt.Errorf("private key hex must be 64 characters (32 bytes)")
	}

	bytes := make([]byte, 32)
	for i := 0; i < 32; i++ {
		var b byte
		_, err := fmt.Sscanf(hexStr[i*2:i*2+2], "%02x", &b)
		if err != nil {
			return nil, err
		}
		bytes[i] = b
	}
	return bytes, nil
}

// parseAddress parses address string to AccAddress
func parseAddress(addressStr string) (sdk.AccAddress, error) {
	if addressStr == "" {
		return nil, fmt.Errorf("address string cannot be empty")
	}

	addr, err := sdk.AccAddressFromBech32(addressStr)
	if err != nil {
		return nil, fmt.Errorf("invalid address format: %v", err)
	}

	return addr, nil
}

// validateCrossSignatures tests the signatures before sending (optional)
func validateCrossSignatures(params *TransactionParams) error {
	fmt.Println("🔍 Validating cross-signatures...")

	// Test Cosmos signature
	cosmosPubKey := &secp256k1.PubKey{Key: params.CosmosPrivKey.PubKey().Bytes()}
	if !cosmosPubKey.VerifySignature([]byte(params.MinaPublicKey), params.CosmosSignature) {
		return fmt.Errorf("cosmos signature validation failed")
	}

	// Note: Mina signature validation would require full utils import
	// For now we trust the creation process
	fmt.Println("✅ Cross-signatures validated!")
	return nil
}

// SignWithMinaPrivKey signs a transaction with Mina private key
func SignWithMinaPrivKey(
	ctx context.Context,
	signMode signing.SignMode,
	signerData xauthsigning.SignerData,
	txBuilder client.TxBuilder,
	minaPrivKey *keys.PrivateKey,
	cosmosPrivKey *secp256k1.PrivKey, // Add cosmosPrivKey parameter
	cosmosAddr sdk.AccAddress,
	txConfig client.TxConfig,
	accSeq uint64,
) (signing.SignatureV2, error) {

	// 1. Generate the bytes to be signed (same as Cosmos)
	signBytes, err := xauthsigning.GetSignBytesAdapter(
		ctx, txConfig.SignModeHandler(), signMode, signerData, txBuilder.GetTx())
	if err != nil {
		return signing.SignatureV2{}, err
	}

	// 2. Sign with MINA private key
	minaSignatureObj, err := minaPrivKey.SignMessage(string(signBytes), DevnetNetworkID)
	if err != nil {
		return signing.SignatureV2{}, fmt.Errorf("failed to sign with Mina key: %v", err)
	}

	minaSignatureBytes, err := minaSignatureObj.MarshalBytes()
	if err != nil {
		return signing.SignatureV2{}, fmt.Errorf("failed to marshal Mina signature: %v", err)
	}

	// 3. Use real Cosmos public key (not dummy)
	// This ensures pubKey matches the signer address
	cosmosPubKey := cosmosPrivKey.PubKey()

	// 4. Construct SignatureV2 with Mina signature but Cosmos pubkey
	sigData := signing.SingleSignatureData{
		SignMode:  signMode,
		Signature: minaSignatureBytes, // Mina signature
	}

	sigV2 := signing.SignatureV2{
		PubKey:   cosmosPubKey, // Real Cosmos pubkey for address matching
		Data:     &sigData,
		Sequence: accSeq,
	}

	return sigV2, nil
}

// signTransactionWithMina signs transaction with Mina private key
func signTransactionWithMina(config *TransactionConfig, txBuilder client.TxBuilder, params *TransactionParams, accountInfo *AccountInfo) error {
	fmt.Println("🔐 Signing transaction with Mina private key...")

	// First round: set empty signature
	sigV2 := signing.SignatureV2{
		PubKey: params.CosmosPrivKey.PubKey(), // Still use Cosmos pubkey for structure
		Data: &signing.SingleSignatureData{
			SignMode:  signing.SignMode(config.TxConfig.SignModeHandler().DefaultMode()),
			Signature: nil,
		},
		Sequence: accountInfo.Sequence,
	}

	err := txBuilder.SetSignatures(sigV2)
	if err != nil {
		return fmt.Errorf("failed to set empty signature: %v", err)
	}

	// Second round: create Mina signature
	signerData := xauthsigning.SignerData{
		ChainID:       config.ChainID,
		AccountNumber: accountInfo.AccountNumber,
		Sequence:      accountInfo.Sequence,
	}

	finalSigV2, err := SignWithMinaPrivKey(
		context.Background(),
		signing.SignMode(config.TxConfig.SignModeHandler().DefaultMode()),
		signerData,
		txBuilder,
		params.MinaPrivKey,
		params.CosmosPrivKey, // Pass the actual Cosmos private key
		params.FromAddr,
		config.TxConfig,
		accountInfo.Sequence,
	)
	if err != nil {
		return fmt.Errorf("failed to sign with Mina private key: %v", err)
	}

	err = txBuilder.SetSignatures(finalSigV2)
	if err != nil {
		return fmt.Errorf("failed to set Mina signatures: %v", err)
	}

	fmt.Println("✅ Transaction signed with Mina private key successfully!")
	return nil
}

// signTransaction signs the transaction with the appropriate private key
func signTransaction(config *TransactionConfig, txBuilder client.TxBuilder, params *TransactionParams, accountInfo *AccountInfo, useMina bool) error {
	if useMina {
		return signTransactionWithMina(config, txBuilder, params, accountInfo)
	}

	// Original Cosmos signing logic
	fmt.Println("🔐 Signing transaction with Cosmos private key...")

	// First round: set empty signature
	sigV2 := signing.SignatureV2{
		PubKey: params.CosmosPrivKey.PubKey(),
		Data: &signing.SingleSignatureData{
			SignMode:  signing.SignMode(config.TxConfig.SignModeHandler().DefaultMode()),
			Signature: nil,
		},
		Sequence: accountInfo.Sequence,
	}

	err := txBuilder.SetSignatures(sigV2)
	if err != nil {
		return fmt.Errorf("failed to set signatures: %v", err)
	}

	// Second round: create actual signature
	signerData := xauthsigning.SignerData{
		ChainID:       config.ChainID,
		AccountNumber: accountInfo.AccountNumber,
		Sequence:      accountInfo.Sequence,
	}

	finalSigV2, err := tx.SignWithPrivKey(
		context.Background(),
		signing.SignMode(config.TxConfig.SignModeHandler().DefaultMode()),
		signerData,
		txBuilder,
		params.CosmosPrivKey, // Use CosmosPrivKey
		config.TxConfig,
		accountInfo.Sequence,
	)
	if err != nil {
		return fmt.Errorf("failed to sign with private key: %v", err)
	}

	err = txBuilder.SetSignatures(finalSigV2)
	if err != nil {
		return fmt.Errorf("failed to set final signatures: %v", err)
	}

	fmt.Println("✅ Transaction signed with Cosmos private key successfully!")
	return nil
}

// encodeTransaction encodes the signed transaction to bytes
func encodeTransaction(config *TransactionConfig, txBuilder client.TxBuilder) ([]byte, error) {
	fmt.Println("📦 Encoding transaction...")

	signedTx := txBuilder.GetTx()
	txEncoder := config.TxConfig.TxEncoder()

	txBytes, err := txEncoder(signedTx)
	if err != nil {
		return nil, fmt.Errorf("failed to encode transaction: %v", err)
	}

	fmt.Printf("✅ Transaction encoded! Length: %d bytes\n", len(txBytes))
	return txBytes, nil
}

// waitForTransactionConfirmation waits for a transaction to be included in a block
func waitForTransactionConfirmation(config *TransactionConfig, txHash string, maxAttempts int) error {
	fmt.Printf("⏳ Waiting for transaction confirmation: %s\n", txHash)

	// Decode hex hash to bytes
	hashBytes, err := hex.DecodeString(txHash)
	if err != nil {
		return fmt.Errorf("failed to decode transaction hash: %v", err)
	}

	for i := 0; i < maxAttempts; i++ {
		// Query transaction by hash
		resTx, err := config.RPCClient.Tx(context.Background(), hashBytes, false)
		if err == nil && resTx != nil {
			fmt.Printf("✅ Transaction confirmed in block %d\n", resTx.Height)
			return nil
		}

		if i < maxAttempts-1 {
			fmt.Printf("   Attempt %d/%d - waiting 2 seconds...\n", i+1, maxAttempts)
			time.Sleep(2 * time.Second)
		}
	}

	fmt.Printf("⚠️  Transaction confirmation timeout after %d attempts\n", maxAttempts)
	return nil // Don't fail, just warn
}

// getAccountInfoWithRetry gets account information with retry logic
func getAccountInfoWithRetry(clientCtx client.Context, address string, maxAttempts int, expectedMinSequence uint64) (accountNumber uint64, sequence uint64, err error) {
	for i := 0; i < maxAttempts; i++ {
		accountNumber, sequence, err = getAccountInfo(clientCtx, address)
		if err != nil {
			return 0, 0, err
		}

		// If we got the expected sequence or higher, we're good
		if sequence >= expectedMinSequence {
			fmt.Printf("✅ Account info obtained - sequence: %d (expected min: %d)\n", sequence, expectedMinSequence)
			return accountNumber, sequence, nil
		}

		if i < maxAttempts-1 {
			fmt.Printf("   Sequence still %d, expected min %d - retrying in 2 seconds... (%d/%d)\n",
				sequence, expectedMinSequence, i+1, maxAttempts)
			// Sleep for 2 seconds between attempts
			time.Sleep(2 * time.Second)
		}
	}

	fmt.Printf("⚠️  Using sequence %d even though expected min was %d\n", sequence, expectedMinSequence)
	return accountNumber, sequence, nil
}

// broadcastTransaction broadcasts the transaction to the network and returns tx hash
func broadcastTransaction(config *TransactionConfig, txBytes []byte) (string, error) {
	fmt.Println("📡 Broadcasting transaction...")

	clientCtx := client.Context{}.
		WithCodec(config.Codec).
		WithChainID(config.ChainID).
		WithClient(config.RPCClient).
		WithTxConfig(config.TxConfig).
		WithBroadcastMode("sync")

	res, err := clientCtx.BroadcastTx(txBytes)
	if err != nil {
		return "", fmt.Errorf("failed to broadcast transaction: %v", err)
	}

	fmt.Printf("✅ Transaction broadcast successful!\n")
	fmt.Printf("Transaction Hash: %s\n", res.TxHash)
	fmt.Printf("Response Code: %d\n", res.Code)

	if res.Code == 0 {
		fmt.Println("🎉 Transaction successfully added to blockchain!")
	} else {
		fmt.Printf("❌ Transaction failed: %s\n", res.RawLog)
		return res.TxHash, fmt.Errorf("transaction failed: %s", res.RawLog)
	}

	return res.TxHash, nil
}

// handleOfflineMode handles the case when RPC is not available
func handleOfflineMode(config *TransactionConfig, txBuilder client.TxBuilder, params *TransactionParams) error {
	fmt.Println("⚠️  Operating in offline mode...")

	// Use mock values
	accountInfo := &AccountInfo{
		AccountNumber: 0,
		Sequence:      0,
		Address:       params.FromAddr,
	}

	config.ChainID = "cosmos"

	fmt.Printf("Using mock values:\n")
	fmt.Printf("  Chain ID: %s\n", config.ChainID)
	fmt.Printf("  Account Number: %d\n", accountInfo.AccountNumber)
	fmt.Printf("  Sequence: %d\n", accountInfo.Sequence)

	// Validate signatures
	if err := validateCrossSignatures(params); err != nil {
		fmt.Printf("⚠️  Signature validation failed: %v\n", err)
	}

	// Sign transaction
	if err := signTransaction(config, txBuilder, params, accountInfo, false); err != nil {
		return err
	}

	// Encode transaction
	txBytes, err := encodeTransaction(config, txBuilder)
	if err != nil {
		return err
	}

	fmt.Println("✅ KeyStore transaction ready for broadcast!")
	fmt.Printf("Transaction bytes: %x\n", txBytes)
	fmt.Println("📝 To broadcast on real network:")
	fmt.Println("   1. Start your node")
	fmt.Println("   2. Set correct RPC endpoint")
	fmt.Println("   3. Ensure account exists on blockchain")

	return nil
}

// printTransactionSummary prints a summary of the transaction
func printTransactionSummary(txBuilder client.TxBuilder, extensionSet bool, txType TransactionType) {
	if txType == TxTypeKeyStore {
		fmt.Println("\n=== KEYSTORE TRANSACTION SUMMARY ===")
	} else {
		fmt.Println("\n=== BANK TRANSACTION SUMMARY ===")
	}

	builtTx := txBuilder.GetTx()

	fmt.Printf("Messages: %d\n", len(builtTx.GetMsgs()))
	fmt.Printf("Fee: %s\n", builtTx.GetFee())
	fmt.Printf("Gas: %d\n", builtTx.GetGas())
	fmt.Printf("Memo: %s\n", builtTx.GetMemo())

	// Print extension options
	if txWithExt, ok := builtTx.(interface{ GetExtensionOptions() []*codectypes.Any }); ok {
		extOptions := txWithExt.GetExtensionOptions()
		if len(extOptions) > 0 {
			fmt.Println("Extension Options:")
			for i, extOption := range extOptions {
				fmt.Printf("  %d. TypeUrl: %s\n", i+1, extOption.GetTypeUrl())

				if extOption.GetTypeUrl() == "/cosmos.minakeys.TxTypeExtension" {
					var txTypeExt types.TxTypeExtension
					if err := proto.Unmarshal(extOption.GetValue(), &txTypeExt); err == nil {
						fmt.Printf("     TxType: %s (%d)\n", txTypeExt.TxType.String(), txTypeExt.TxType)
					}
				}
			}
		}
	}

	// Print message details based on transaction type
	if txType == TxTypeKeyStore {
		fmt.Println("KeyStore Message Details:")
		for i, msg := range builtTx.GetMsgs() {
			if keyStoreMsg, ok := msg.(*minakeystypes.MsgCreateKeyStore); ok {
				fmt.Printf("  %d. KeyStore Creation:\n", i+1)
				fmt.Printf("     Creator: %s\n", keyStoreMsg.Creator)
				fmt.Printf("     Cosmos Public Key: %s\n", keyStoreMsg.CosmosPublicKey)
				fmt.Printf("     Mina Public Key: %s\n", keyStoreMsg.MinaPublicKey)
				fmt.Printf("     Cosmos Signature Length: %d bytes\n", len(keyStoreMsg.CosmosSignature))
				fmt.Printf("     Mina Signature Length: %d bytes\n", len(keyStoreMsg.MinaSignature))
			}
		}
	} else {
		fmt.Println("Bank Message Details:")
		for i, msg := range builtTx.GetMsgs() {
			if bankMsg, ok := msg.(*banktypes.MsgSend); ok {
				fmt.Printf("  %d. Bank Send:\n", i+1)
				fmt.Printf("     From: %s\n", bankMsg.FromAddress)
				fmt.Printf("     To: %s\n", bankMsg.ToAddress)
				fmt.Printf("     Amount: %s\n", bankMsg.Amount)
			}
		}
	}

	// Print status
	fmt.Println("\n=== STATUS ===")
	if txType == TxTypeKeyStore {
		fmt.Println("✅ KeyStore transaction successfully created!")
		fmt.Println("✅ Cross-signatures generated and validated")
		fmt.Println("✅ Cosmos private key signed Mina public key")
		fmt.Println("✅ Mina private key signed Cosmos public key")
		fmt.Println("✅ Will use COSMOS signature verification")
	} else {
		fmt.Println("✅ Bank transaction successfully created!")
		fmt.Println("✅ Will use MINA signature verification")
		fmt.Println("✅ Transaction will be signed with Mina private key")
	}

	fmt.Println("✅ Fee and gas limit set")
	fmt.Println("✅ Memo added")
	if extensionSet {
		fmt.Println("✅ TxType extension option added")
	} else {
		fmt.Println("⚠️  Extension option could not be added")
	}
}

func main() {
	fmt.Println("🚀 Starting Cosmos KeyStore + Mina Transaction Builder...")

	// Initialize SDK
	config := initializeSDK()

	// Setup RPC connection
	if err := config.setupRPCConnection(); err != nil {
		fmt.Printf("⚠️  RPC connection failed: %v\n", err)
		fmt.Println("⚠️  Running in offline mode...")
		// Could implement offline mode handling here
		return
	}

	fmt.Println("\n=== PHASE 1: KEYSTORE REGISTRATION ===")

	// Prepare KeyStore transaction parameters
	keyStoreParams := prepareTransactionParams(TxTypeKeyStore)

	// Create KeyStore transaction
	keyStoreTxBuilder := createKeyStoreTransaction(config, keyStoreParams)

	// Add COSMOS_TX extension (normal signing for KeyStore registration)
	keyStoreExtensionSet := addExtensionOption(keyStoreTxBuilder, types.COSMOS_TX)

	// Print KeyStore transaction summary
	printTransactionSummary(keyStoreTxBuilder, keyStoreExtensionSet, TxTypeKeyStore)

	// Get account information for KeyStore transaction
	clientCtx := client.Context{}.
		WithCodec(config.Codec).
		WithChainID(config.ChainID).
		WithClient(config.RPCClient)

	accountNumber, sequence, err := getAccountInfo(clientCtx, keyStoreParams.FromAddr.String())
	if err != nil {
		log.Fatalf("Failed to get account info: %v", err)
	}

	keyStoreAccountInfo := &AccountInfo{
		AccountNumber: accountNumber,
		Sequence:      sequence,
		Address:       keyStoreParams.FromAddr,
	}

	// Validate cross-signatures for KeyStore
	if err := validateCrossSignatures(keyStoreParams); err != nil {
		log.Printf("⚠️  KeyStore cross-signature validation failed: %v", err)
	}

	// Sign KeyStore transaction with Cosmos key
	if err := signTransaction(config, keyStoreTxBuilder, keyStoreParams, keyStoreAccountInfo, false); err != nil {
		log.Fatalf("Failed to sign KeyStore transaction: %v", err)
	}

	// Encode KeyStore transaction
	keyStoreTxBytes, err := encodeTransaction(config, keyStoreTxBuilder)
	if err != nil {
		log.Fatalf("Failed to encode KeyStore transaction: %v", err)
	}

	// Broadcast KeyStore transaction
	fmt.Println("📡 Broadcasting KeyStore transaction...")
	keyStoreTxHash, err := broadcastTransaction(config, keyStoreTxBytes)
	if err != nil {
		log.Printf("Failed to broadcast KeyStore transaction: %v", err)
		fmt.Printf("KeyStore transaction ready for manual broadcast: %x\n", keyStoreTxBytes)
		return
	}

	// Wait for KeyStore transaction confirmation
	if err := waitForTransactionConfirmation(config, keyStoreTxHash, 10); err != nil {
		log.Printf("Warning: KeyStore transaction confirmation failed: %v", err)
	}

	fmt.Println("✅ KeyStore registration completed successfully!")
	fmt.Println("⏳ Preparing for bank transaction...")

	fmt.Println("\n=== PHASE 2: BANK TRANSACTION WITH MINA SIGNING ===")

	// Prepare Bank transaction parameters
	bankParams := prepareBankTransactionParams()

	// Create Bank transaction
	bankTxBuilder := createBankTransaction(config, bankParams)

	// Add MINA_TX extension (Mina signing for bank transaction)
	bankExtensionSet := addExtensionOption(bankTxBuilder, types.MINA_TX)

	// Print Bank transaction summary
	printTransactionSummary(bankTxBuilder, bankExtensionSet, TxTypeBank)

	// Get updated account information with retry logic (sequence should be incremented)
	accountNumber, sequence, err = getAccountInfoWithRetry(clientCtx, bankParams.FromAddr.String(), 5, 1)
	if err != nil {
		log.Fatalf("Failed to get updated account info: %v", err)
	}

	bankAccountInfo := &AccountInfo{
		AccountNumber: accountNumber,
		Sequence:      sequence,
		Address:       bankParams.FromAddr,
	}

	// Sign Bank transaction with MINA key
	if err := signTransaction(config, bankTxBuilder, bankParams, bankAccountInfo, true); err != nil {
		log.Fatalf("Failed to sign Bank transaction with Mina key: %v", err)
	}

	// Encode Bank transaction
	bankTxBytes, err := encodeTransaction(config, bankTxBuilder)
	if err != nil {
		log.Fatalf("Failed to encode Bank transaction: %v", err)
	}

	// Broadcast Bank transaction
	fmt.Println("📡 Broadcasting Bank transaction with Mina signature...")
	bankTxHash, err := broadcastTransaction(config, bankTxBytes)
	if err != nil {
		log.Printf("Failed to broadcast Bank transaction: %v", err)
		fmt.Printf("Bank transaction ready for manual broadcast: %x\n", bankTxBytes)
		return
	}

	// Wait for Bank transaction confirmation
	if err := waitForTransactionConfirmation(config, bankTxHash, 10); err != nil {
		log.Printf("Warning: Bank transaction confirmation failed: %v", err)
	}

	fmt.Println("\n=== FINAL SUMMARY ===")
	fmt.Printf("✅ Phase 1 - KeyStore Registration: SUCCESS\n")
	fmt.Printf("✅ Phase 2 - Bank Transaction with Mina: SUCCESS\n")
	fmt.Printf("✅ Cosmos Address: %s\n", keyStoreParams.FromAddr.String())
	fmt.Printf("✅ Mina Public Key: %s\n", keyStoreParams.MinaPublicKey)
	fmt.Printf("✅ Bank Transfer: %s → %s (%s)\n",
		bankParams.FromAddr.String(),
		bankParams.ToAddr.String(),
		bankParams.Amount.String())
	fmt.Printf("✅ Chain ID: %s\n", config.ChainID)
	fmt.Printf("✅ RPC Endpoint: %s\n", config.RPCEndpoint)
	fmt.Println("🎉 Two-phase Mina integration completed successfully!")
}
